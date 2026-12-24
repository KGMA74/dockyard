package packages

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"

	"dockyard/internal/reference"
)

func mavenMediaType(filename string) string {
	switch path.Ext(filename) {
	case ".jar", ".war", ".ear":
		return "application/java-archive"
	case ".pom", ".xml":
		return "application/xml"
	case ".module", ".json":
		return "application/json"
	case ".asc":
		return "text/plain"
	}
	return "application/octet-stream"
}

func (h *Handler) mavenPut(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	created, err := h.svc.AddFile(File{
		Format: p.Format, Name: p.Name, Repo: p.Repo, Version: p.Version, Filename: p.Filename,
		MediaType: mavenMediaType(p.Filename), Actor: actor(r),
	}, http.MaxBytesReader(w, r.Body, h.maxBytes))
	h.recordPublish(r, p, p.Version, created, err)
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusCreated)
	return nil
}

func (h *Handler) checksumOf(p reference.PackagePath) (string, error) {
	f, err := h.svc.db.PackageFileByName(p.Repo, p.Version, p.Filename)
	if err != nil {
		return "", err
	}
	switch p.Checksum {
	case "sha1":
		return f.SHA1, nil
	case "md5":
		return f.MD5, nil
	case "sha512":
		return f.SHA512, nil
	}
	return strings.TrimPrefix(f.Digest, "sha256:"), nil
}

func (h *Handler) mavenChecksum(w http.ResponseWriter, p reference.PackagePath) error {
	sum, err := h.checksumOf(p)
	if err == nil {
		writeText(w, "text/plain", []byte(sum))
	}
	return err
}

// mavenVerify compares the checksum the client computed with ours. There is
// nothing to store: checksums are served from the index.
func (h *Handler) mavenVerify(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	sum, err := h.checksumOf(p)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil {
		return err
	}
	// Some tools write "<sum>  <file>", as sha1sum does.
	fields := strings.Fields(string(body))
	if len(fields) == 0 || !strings.EqualFold(fields[0], sum) {
		return badRequest{errors.New(p.Checksum + " checksum does not match the uploaded " + p.Filename)}
	}
	w.WriteHeader(http.StatusCreated)
	return nil
}

type mavenVersioning struct {
	Latest      string   `xml:"latest"`
	Release     string   `xml:"release"`
	Versions    []string `xml:"versions>version"`
	LastUpdated string   `xml:"lastUpdated"`
}

type mavenMetadata struct {
	XMLName    xml.Name        `xml:"metadata"`
	GroupID    string          `xml:"groupId"`
	ArtifactID string          `xml:"artifactId"`
	Versioning mavenVersioning `xml:"versioning"`
}

// mavenMetadata generates the list of versions Maven and Gradle read to
// resolve ranges and "latest". Same input, same bytes: its checksum is
// requested separately.
func (h *Handler) mavenMetadata(w http.ResponseWriter, p reference.PackagePath) error {
	files, err := h.svc.db.PackageFiles(p.Repo)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return ErrNotFound
	}
	group, artifact, _ := strings.Cut(p.Name, ":")
	doc := mavenMetadata{GroupID: group, ArtifactID: artifact}
	updated := ""
	for _, f := range files {
		if !slices.Contains(doc.Versioning.Versions, f.Version) {
			doc.Versioning.Versions = append(doc.Versioning.Versions, f.Version)
		}
		updated = max(updated, f.CreatedAt)
	}
	slices.SortFunc(doc.Versioning.Versions, compareVersions)
	doc.Versioning.Latest = doc.Versioning.Versions[len(doc.Versioning.Versions)-1]
	doc.Versioning.Release = doc.Versioning.Latest
	// 2026-12-08T16:59:20.000Z → 20261208165920
	doc.Versioning.LastUpdated = strings.NewReplacer("-", "", "T", "", ":", "").Replace(strings.Split(updated, ".")[0])

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	buf.WriteByte('\n')
	switch p.Checksum {
	case "":
		writeText(w, "application/xml", buf.Bytes())
	case "sha1":
		writeSum(w, sha1.Sum(buf.Bytes()))
	case "md5":
		writeSum(w, md5.Sum(buf.Bytes()))
	case "sha256":
		writeSum(w, sha256.Sum256(buf.Bytes()))
	case "sha512":
		writeSum(w, sha512.Sum512(buf.Bytes()))
	}
	return nil
}

func writeSum[T [16]byte | [20]byte | [32]byte | [64]byte](w http.ResponseWriter, sum T) {
	writeText(w, "text/plain", fmt.Appendf(nil, "%x", sum))
}

func writeText(w http.ResponseWriter, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(body)
}
