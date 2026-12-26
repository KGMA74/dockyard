package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"dockyard/internal/reference"
)

// PHP and Go libraries are not built: what is published is the source, as
// Packagist and Go's proxy take it from git. The CLI does the same with the
// last commit of a directory, so that a file left lying around (.env, a
// build) never ends up in a library.

// publishDirectory publishes the PHP package or the Go module in dir.
func (p *Publisher) publishDirectory(dir string) error {
	isFile := func(name string) bool {
		info, err := os.Stat(filepath.Join(dir, name))
		return err == nil && info.Mode().IsRegular()
	}
	php, golang := isFile("composer.json"), isFile("go.mod")
	switch {
	case php && golang:
		return fmt.Errorf("%s holds both a composer.json and a go.mod: publish them from separate directories", dir)
	case !php && !golang:
		return fmt.Errorf("%s: no composer.json nor go.mod. For the other libraries, pass the files the build made", dir)
	}
	archive, err := git(dir, "-c", "core.autocrlf=input", "-c", "core.eol=lf", "archive", "--format=zip", "HEAD", ".")
	if err != nil {
		return fmt.Errorf("%s: only what is committed is published: %w", dir, err)
	}
	version := p.Version
	if version == "" {
		tag, err := git(dir, "describe", "--tags", "--exact-match", "HEAD")
		if err != nil {
			return errors.New("which version? Pass --version, or tag the commit (git tag v1.0.0)")
		}
		version = strings.TrimSpace(string(tag))
	}
	if left, err := git(dir, "status", "--porcelain", "--", "."); err == nil && len(left) > 0 {
		p.say("Note: the changes that are not committed are left out")
	}
	if php {
		return p.publishComposer(archive, version)
	}
	return p.publishGo(archive, version)
}

func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := cmd.Run(); err != nil {
		if text := strings.TrimSpace(problem.String()); text != "" {
			return nil, errors.New(text)
		}
		return nil, err
	}
	return out.Bytes(), nil
}

// isComposerJSON matches where Composer looks for it: at the top of an
// archive, or in its only directory.
func isComposerJSON(name string) bool {
	return path.Base(name) == "composer.json" && strings.Count(name, "/") <= 1
}

func (p *Publisher) publishComposer(archive []byte, version string) error {
	raw, err := fileInZip(archive, isComposerJSON)
	if err != nil {
		return fmt.Errorf("composer.json: %w", err)
	}
	var doc struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("composer.json: %w", err)
	}
	if version = firstNonEmpty(version, doc.Version); version == "" {
		return errors.New("which version? Pass --version")
	}
	version = strings.TrimPrefix(version, "v")
	name := strings.ToLower(doc.Name)
	if _, err := reference.ComposerRepo(name); err != nil {
		return fmt.Errorf("composer.json: name %q: %w", doc.Name, err)
	}
	if err := reference.CheckComposerVersion(version); err != nil {
		return fmt.Errorf("%s: %w", version, err)
	}
	if err := p.send(http.MethodPut, "/composer/files/"+name+"/"+version+".zip", archive, "application/zip"); err != nil {
		return err
	}
	p.say("Published %s %s", name, version)
	return nil
}

var reModuleLine = regexp.MustCompile(`(?m)^[ \t]*module[ \t]+"?([^\s"]+)"?`)

func (p *Publisher) publishGo(archive []byte, version string) error {
	raw, err := fileInZip(archive, func(name string) bool { return name == "go.mod" })
	if err != nil {
		return fmt.Errorf("go.mod: %w", err)
	}
	m := reModuleLine.FindSubmatch(raw)
	if m == nil {
		return errors.New("go.mod names no module")
	}
	module := string(m[1])
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	if _, err := reference.GoRepo(module); err != nil {
		return fmt.Errorf("%s: %w", module, err)
	}
	if err := reference.CheckGoVersion(module, version); err != nil {
		return fmt.Errorf("%s %s: %w", module, version, err)
	}
	if archive, err = goModuleZip(archive, module+"@"+version+"/"); err != nil {
		return err
	}
	target := "/go/" + reference.EscapeGo(module) + "/@v/" + reference.EscapeGo(version) + ".zip"
	if err := p.send(http.MethodPut, target, archive, "application/zip"); err != nil {
		return err
	}
	p.say("Published %s %s", module, version)
	return nil
}

// goModuleZip repacks a source archive as a module proxy serves it: every
// file under module@version/, without the modules nested in it, the vendored
// packages and what is not a regular file.
func goModuleZip(archive []byte, prefix string) ([]byte, error) {
	in, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	var nested []string
	for _, f := range in.File {
		if dir, base := path.Split(f.Name); base == "go.mod" && dir != "" {
			nested = append(nested, dir)
		}
	}
	files := slices.DeleteFunc(slices.Clone(in.File), func(f *zip.File) bool {
		return !f.Mode().IsRegular() || vendored(f.Name) ||
			slices.ContainsFunc(nested, func(dir string) bool { return strings.HasPrefix(f.Name, dir) })
	})
	slices.SortFunc(files, func(a, b *zip.File) int { return strings.Compare(a.Name, b.Name) })

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range files {
		// No date: the same commit always gives the same archive.
		w, err := zw.Create(prefix + f.Name)
		if err != nil {
			return nil, err
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(w, r)
		_ = r.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// vendored reports whether name is in a package copied under vendor/.
func vendored(name string) bool {
	rest, ok := strings.CutPrefix(name, "vendor/")
	if !ok {
		if _, rest, ok = strings.Cut(name, "/vendor/"); !ok {
			return false
		}
	}
	return strings.Contains(rest, "/")
}
