package cli

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// What the build tools leave in build/ or dist/ already says what it is:
// the CLI reads the coordinates from the files, never from flags, so a
// library cannot be published under a name its own files contradict.

// maxMetadataBytes bounds what is read from an archive to find its metadata.
const maxMetadataBytes = 4 << 20

// mavenCoordinates are what a POM declares about itself.
type mavenCoordinates struct {
	GroupID    string
	ArtifactID string
	Version    string
}

// Prefix is how every file of this version is named: auth-1.0.0.jar,
// auth-1.0.0-sources.jar, auth-1.0.0.pom…
func (m mavenCoordinates) Prefix() string { return m.ArtifactID + "-" + m.Version }

// Dir is where the version's files live under /maven.
func (m mavenCoordinates) Dir() string {
	return strings.ReplaceAll(m.GroupID, ".", "/") + "/" + m.ArtifactID + "/" + m.Version
}

func readPOM(file string) (mavenCoordinates, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return mavenCoordinates{}, err
	}
	var pom struct {
		GroupID    string `xml:"groupId"`
		ArtifactID string `xml:"artifactId"`
		Version    string `xml:"version"`
		Parent     struct {
			GroupID string `xml:"groupId"`
			Version string `xml:"version"`
		} `xml:"parent"`
	}
	if err := xml.Unmarshal(raw, &pom); err != nil {
		return mavenCoordinates{}, fmt.Errorf("%s: not a POM: %w", file, err)
	}
	// A module inherits what it does not declare from its parent.
	coords := mavenCoordinates{
		GroupID:    firstNonEmpty(pom.GroupID, pom.Parent.GroupID),
		ArtifactID: pom.ArtifactID,
		Version:    firstNonEmpty(pom.Version, pom.Parent.Version),
	}
	for field, value := range map[string]string{"groupId": coords.GroupID, "artifactId": coords.ArtifactID, "version": coords.Version} {
		if value == "" {
			return coords, fmt.Errorf("%s: no %s", file, field)
		}
		if strings.Contains(value, "${") {
			// The POM in src/ still has its placeholders; the one Maven
			// and Gradle publish has them resolved.
			return coords, fmt.Errorf("%s: %s is %q: publish the generated POM (target/ or build/publications/)", file, field, value)
		}
	}
	return coords, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// npmManifest is the package.json found inside an npm tarball.
type npmManifest struct {
	Name    string
	Version string
	Raw     map[string]any // the whole document, sent as the version's metadata
}

func readNpmTarball(tarball []byte) (npmManifest, error) {
	raw, err := fileInTarGz(tarball, func(name string) bool {
		// npm pack writes package/package.json; some tools use another
		// top directory, never a deeper one.
		dir, base := path.Split(strings.TrimPrefix(name, "./"))
		return base == "package.json" && strings.Count(dir, "/") == 1
	})
	if err != nil {
		return npmManifest{}, fmt.Errorf("package.json: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return npmManifest{}, fmt.Errorf("package.json: %w", err)
	}
	name, _ := doc["name"].(string)
	version, _ := doc["version"].(string)
	if name == "" || version == "" {
		return npmManifest{}, errors.New("package.json has no name or version")
	}
	return npmManifest{Name: name, Version: version, Raw: doc}, nil
}

// pypiMetadata is the core metadata of a wheel or a source distribution.
type pypiMetadata struct {
	MetadataVersion string
	Name            string
	Version         string
	Summary         string
	RequiresPython  string
	RequiresDist    []string
	FileType        string // bdist_wheel or sdist, as twine says it
}

// readPypiDistribution finds METADATA in a wheel, PKG-INFO in an sdist.
func readPypiDistribution(file string) (pypiMetadata, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return pypiMetadata{}, err
	}
	base := filepath.Base(file)
	var doc []byte
	fileType := "sdist"
	switch {
	case strings.HasSuffix(base, ".whl"):
		fileType = "bdist_wheel"
		doc, err = fileInZip(raw, func(name string) bool {
			dir, f := path.Split(name)
			return f == "METADATA" && strings.HasSuffix(dir, ".dist-info/") && strings.Count(dir, "/") == 1
		})
	case strings.HasSuffix(base, ".tar.gz"):
		doc, err = fileInTarGz(raw, topLevel("PKG-INFO"))
	case strings.HasSuffix(base, ".zip"):
		doc, err = fileInZip(raw, topLevel("PKG-INFO"))
	default:
		return pypiMetadata{}, fmt.Errorf("%s: not a wheel or a source distribution", base)
	}
	if err != nil {
		return pypiMetadata{}, fmt.Errorf("%s: %w", base, err)
	}
	meta, err := parseCoreMetadata(doc)
	if err != nil {
		return meta, fmt.Errorf("%s: %w", base, err)
	}
	meta.FileType = fileType
	return meta, nil
}

// topLevel matches <project>-<version>/<name>, the layout of an sdist.
func topLevel(name string) func(string) bool {
	return func(entry string) bool {
		dir, base := path.Split(strings.TrimPrefix(entry, "./"))
		return base == name && strings.Count(dir, "/") == 1
	}
}

// parseCoreMetadata reads the e-mail-style headers of METADATA / PKG-INFO.
// The body, the long description, is not needed.
func parseCoreMetadata(doc []byte) (pypiMetadata, error) {
	headers, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(doc))).ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return pypiMetadata{}, fmt.Errorf("unreadable metadata: %w", err)
	}
	meta := pypiMetadata{
		MetadataVersion: headers.Get("Metadata-Version"),
		Name:            headers.Get("Name"),
		Version:         headers.Get("Version"),
		Summary:         headers.Get("Summary"),
		RequiresPython:  headers.Get("Requires-Python"),
		RequiresDist:    headers.Values("Requires-Dist"),
	}
	if meta.Name == "" || meta.Version == "" {
		return meta, errors.New("metadata has no Name or Version")
	}
	return meta, nil
}

func fileInTarGz(archive []byte, match func(string) bool) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("not a gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("not found in the archive")
		}
		if err != nil {
			return nil, fmt.Errorf("unreadable archive: %w", err)
		}
		if h.Typeflag == tar.TypeReg && match(h.Name) {
			return readLimited(tr)
		}
	}
}

func fileInZip(archive []byte, match func(string) bool) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("not a zip archive: %w", err)
	}
	for _, f := range zr.File {
		if !match(f.Name) {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer func() { _ = r.Close() }()
		return readLimited(r)
	}
	return nil, errors.New("not found in the archive")
}

func readLimited(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxMetadataBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxMetadataBytes {
		return nil, errors.New("metadata file too large")
	}
	return raw, nil
}
