package cli

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// Publishing goes through the same endpoints as Gradle, npm and twine, with
// the same Basic credentials (a robot account in CI): the CLI is one more
// build tool, it gets no other rights than they do.

// Publisher sends library files to a Dockyard server.
type Publisher struct {
	Server   string
	Username string
	Password string
	Version  string // for PHP and Go; empty: the tag of the commit
	HTTP     *http.Client
	Out      io.Writer
}

func (p *Publisher) say(format string, args ...any) {
	if p.Out != nil {
		_, _ = fmt.Fprintf(p.Out, format+"\n", args...)
	}
}

func (p *Publisher) send(method, path string, body []byte, contentType string) error {
	req, err := http.NewRequest(method, p.Server+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.SetBasicAuth(p.Username, p.Password)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := p.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %w", method, path, apiError(resp))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// PublishMaven uploads one version: its POM and the files built next to it
// (jar, sources, javadoc, Gradle module…), each followed by its SHA-1, which
// the server checks against what it stored.
func (p *Publisher) PublishMaven(pom string, files []string) error {
	coords, err := readPOM(pom)
	if err != nil {
		return err
	}
	type upload struct{ local, remote string }
	uploads := make([]upload, 0, len(files)+1)
	for _, f := range files {
		name := filepath.Base(f)
		if !strings.HasPrefix(name, coords.Prefix()) {
			return fmt.Errorf("%s does not belong to %s:%s:%s: its name must start with %s",
				name, coords.GroupID, coords.ArtifactID, coords.Version, coords.Prefix())
		}
		uploads = append(uploads, upload{f, name})
	}
	// Last, as Gradle and Maven do: a build reading the version sees it
	// complete or not at all.
	uploads = append(uploads, upload{pom, coords.Prefix() + ".pom"})

	for _, u := range uploads {
		raw, err := os.ReadFile(u.local)
		if err != nil {
			return err
		}
		target := "/maven/" + coords.Dir() + "/" + u.remote
		if err := p.send(http.MethodPut, target, raw, "application/octet-stream"); err != nil {
			return err
		}
		sum := sha1.Sum(raw)
		if err := p.send(http.MethodPut, target+".sha1", []byte(hex.EncodeToString(sum[:])), "text/plain"); err != nil {
			return err
		}
	}
	p.say("Published %s:%s:%s (%d files)", coords.GroupID, coords.ArtifactID, coords.Version, len(uploads))
	return nil
}

// PublishNpm sends a tarball made by npm pack, as npm publish would.
func (p *Publisher) PublishNpm(file, distTag string) error {
	tarball, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	pkg, err := readNpmTarball(tarball)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	if distTag == "" {
		distTag = "latest"
	}
	short := pkg.Name[strings.LastIndex(pkg.Name, "/")+1:]
	filename := short + "-" + pkg.Version + ".tgz"
	s1, s512 := sha1.Sum(tarball), sha512.Sum512(tarball)

	meta := pkg.Raw
	meta["_id"] = pkg.Name + "@" + pkg.Version
	meta["dist"] = map[string]any{
		"shasum":    hex.EncodeToString(s1[:]),
		"integrity": "sha512-" + base64.StdEncoding.EncodeToString(s512[:]),
		"tarball":   p.Server + "/npm/" + pkg.Name + "/-/" + filename,
	}
	doc := map[string]any{
		"_id":         pkg.Name,
		"name":        pkg.Name,
		"description": meta["description"],
		"dist-tags":   map[string]string{distTag: pkg.Version},
		"versions":    map[string]any{pkg.Version: meta},
		"_attachments": map[string]any{filename: map[string]any{
			"content_type": "application/octet-stream",
			"data":         base64.StdEncoding.EncodeToString(tarball),
			"length":       len(tarball),
		}},
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	// npm escapes the scope's slash: /npm/@team%2fauth.
	target := "/npm/" + strings.Replace(pkg.Name, "/", "%2f", 1)
	if err := p.send(http.MethodPut, target, body, "application/json"); err != nil {
		return err
	}
	p.say("Published %s@%s (dist-tag %s)", pkg.Name, pkg.Version, distTag)
	return nil
}

// PublishPypi uploads a wheel or an sdist, with the form twine sends.
func (p *Publisher) PublishPypi(file string) error {
	meta, err := readPypiDistribution(file)
	if err != nil {
		return err
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(content)

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := [][2]string{
		{":action", "file_upload"},
		{"protocol_version", "1"},
		{"metadata_version", meta.MetadataVersion},
		{"name", meta.Name},
		{"version", meta.Version},
		{"summary", meta.Summary},
		{"requires_python", meta.RequiresPython},
		{"filetype", meta.FileType},
		{"sha256_digest", hex.EncodeToString(sum[:])},
	}
	for _, dep := range meta.RequiresDist {
		fields = append(fields, [2]string{"requires_dist", dep})
	}
	for _, f := range fields {
		if f[1] == "" {
			continue
		}
		if err := form.WriteField(f[0], f[1]); err != nil {
			return err
		}
	}
	part, err := form.CreateFormFile("content", filepath.Base(file))
	if err != nil {
		return err
	}
	if _, err := part.Write(content); err != nil {
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}
	if err := p.send(http.MethodPost, "/pypi/", body.Bytes(), form.FormDataContentType()); err != nil {
		return err
	}
	p.say("Published %s %s (%s)", meta.Name, meta.Version, filepath.Base(file))
	return nil
}

// Publish sorts files by ecosystem: a .pom takes the files built with it,
// each .tgz is an npm package, each .whl or sdist a Python distribution. A
// directory is a PHP package or a Go module.
func (p *Publisher) Publish(files []string, distTag string) error {
	var poms, mavenFiles, npm, pypi, composer, directories []string
	withPOM := false
	for _, f := range files {
		withPOM = withPOM || isPOM(filepath.Base(f))
	}
	for _, f := range files {
		name := filepath.Base(f)
		info, err := os.Stat(f)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			directories = append(directories, f)
		case isPOM(name):
			poms = append(poms, f)
		case strings.HasSuffix(name, ".tgz"):
			npm = append(npm, f)
		case strings.HasSuffix(name, ".zip") && !withPOM && isComposerArchive(f):
			composer = append(composer, f)
		// A .zip next to a POM is a Maven artifact (a distribution); alone,
		// an old-style Python sdist.
		case strings.HasSuffix(name, ".whl"), strings.HasSuffix(name, ".tar.gz"),
			strings.HasSuffix(name, ".zip") && !withPOM:
			pypi = append(pypi, f)
		case strings.HasSuffix(name, ".crate"):
			return fmt.Errorf("%s: publish crates with cargo publish --registry dockyard (see LIBRARIES.md)", name)
		default:
			mavenFiles = append(mavenFiles, f)
		}
	}
	if len(poms) > 1 {
		return errors.New("one Maven version at a time: pass a single POM")
	}
	if len(mavenFiles) > 0 && len(poms) == 0 {
		return fmt.Errorf("%s: a Maven file needs its POM alongside", filepath.Base(mavenFiles[0]))
	}
	if len(poms) == 1 {
		if err := p.PublishMaven(poms[0], mavenFiles); err != nil {
			return err
		}
	}
	for _, f := range npm {
		if err := p.PublishNpm(f, distTag); err != nil {
			return err
		}
	}
	for _, f := range pypi {
		if err := p.PublishPypi(f); err != nil {
			return err
		}
	}
	for _, f := range composer {
		archive, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := p.publishComposer(archive, p.Version); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
	}
	for _, dir := range directories {
		if err := p.publishDirectory(dir); err != nil {
			return err
		}
	}
	return nil
}

// isComposerArchive tells the zip of a PHP package from an old Python sdist.
func isComposerArchive(file string) bool {
	archive, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	_, err = fileInZip(archive, isComposerJSON)
	return err == nil
}

// isPOM recognises the POM Maven leaves in target/ (auth-1.0.0.pom, or the
// project's pom.xml) and the one Gradle writes (pom-default.xml).
func isPOM(name string) bool {
	return strings.HasSuffix(name, ".pom") || name == "pom.xml" || name == "pom-default.xml"
}

func publishCmd() *cobra.Command {
	var server, username, distTag, version string
	var tokenStdin bool
	cmd := &cobra.Command{
		Use:   "publish <file or directory>...",
		Short: "Publish library files: a .pom with its jars, npm .tgz, Python .whl or sdist, or the directory of a PHP package or Go module",
		Long: `Publish what a build produced, with a robot account as in CI.

  dockyard-cli libraries publish build/publications/lib/pom-default.xml build/libs/auth-1.0.0*.jar
  dockyard-cli libraries publish team-auth-1.0.0.tgz --tag beta
  dockyard-cli libraries publish dist/*
  dockyard-cli libraries publish .                   # PHP or Go, at the tag of the commit
  dockyard-cli libraries publish . --version 1.0.0

PHP packages and Go modules are published from the last commit of their
directory, not from the files as they are.

Credentials come from DOCKYARD_USER and DOCKYARD_TOKEN (or --token-stdin),
the server from --server, DOCKYARD_SERVER or the one you logged in to.
Crates go through cargo publish.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := newPublisher(server, username, tokenStdin, cmd.InOrStdin())
			if err != nil {
				return err
			}
			p.Out, p.Version = cmd.OutOrStdout(), version
			return p.Publish(args, distTag)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "registry address (default DOCKYARD_SERVER, then the login's)")
	cmd.Flags().StringVarP(&username, "username", "u", "", "account (default DOCKYARD_USER)")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read the secret from stdin instead of DOCKYARD_TOKEN")
	cmd.Flags().StringVar(&distTag, "tag", "latest", "npm dist-tag to point at the new version")
	cmd.Flags().StringVar(&version, "version", "", "PHP and Go: the version (default: the git tag of the commit)")
	return cmd
}

func newPublisher(server, username string, tokenStdin bool, stdin io.Reader) (*Publisher, error) {
	server = firstNonEmpty(server, os.Getenv("DOCKYARD_SERVER"))
	if server == "" {
		if cfg, err := LoadConfig(); err == nil {
			server = cfg.Server
		}
	}
	if server == "" {
		return nil, errors.New("no server: pass --server, set DOCKYARD_SERVER or log in")
	}
	username = firstNonEmpty(username, os.Getenv("DOCKYARD_USER"))
	password := os.Getenv("DOCKYARD_TOKEN")
	if tokenStdin {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		password = strings.TrimSpace(line)
	}
	if username == "" || password == "" {
		return nil, errors.New("credentials required: DOCKYARD_USER and DOCKYARD_TOKEN (a robot account, or your CLI secret)")
	}
	return &Publisher{Server: strings.TrimRight(server, "/"), Username: username, Password: password}, nil
}
