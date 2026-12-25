package packages

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"dockyard/internal/reference"
	"dockyard/internal/store"
)

// A version of a library is one OCI manifest: files are layers, like the
// layers of an image. That is what keeps them out of the garbage collector's
// reach, and what lets both storage backends hold libraries unchanged.

const (
	manifestMediaType = "application/vnd.oci.image.manifest.v1+json"
	emptyMediaType    = "application/vnd.oci.empty.v1+json"

	annTitle     = "org.opencontainers.image.title"
	annVersion   = "org.opencontainers.image.version"
	annCreated   = "org.opencontainers.image.created"
	annCreatedBy = "vnd.dockyard.created-by"
	annSHA1      = "vnd.dockyard.sha1"
	annMD5       = "vnd.dockyard.md5"
	annSHA512    = "vnd.dockyard.sha512"
)

var emptyConfig = []byte("{}")

type descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type manifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	MediaType     string            `json:"mediaType"`
	ArtifactType  string            `json:"artifactType"`
	Config        descriptor        `json:"config"`
	Layers        []descriptor      `json:"layers"`
	Annotations   map[string]string `json:"annotations"`
}

func artifactType(format reference.PackageFormat) string {
	return "application/vnd.dockyard.package." + string(format) + ".v1"
}

// metadataType is the config of a version whose ecosystem describes it.
func metadataType(format reference.PackageFormat) string {
	return "application/vnd.dockyard." + string(format) + ".package.v1+json"
}

// newManifest starts a version. The version annotation is not decoration: it
// makes two versions with the same files different manifests, and deleting a
// manifest removes every tag that points at it.
func newManifest(format reference.PackageFormat, name, version string) *manifest {
	return &manifest{
		SchemaVersion: 2,
		MediaType:     manifestMediaType,
		ArtifactType:  artifactType(format),
		Layers:        []descriptor{},
		Annotations:   map[string]string{annTitle: name, annVersion: version},
	}
}

var errNotPackage = errors.New("not a library manifest")

func parseManifest(raw []byte, format reference.PackageFormat) (*manifest, error) {
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m.ArtifactType != artifactType(format) || m.Annotations[annVersion] == "" {
		return nil, errNotPackage
	}
	return &m, nil
}

func (m *manifest) encode() (raw []byte, digest string, err error) {
	raw, err = json.Marshal(m)
	return raw, digestOf(raw), err
}

func (m *manifest) file(filename string) *descriptor {
	for i := range m.Layers {
		if m.Layers[i].Annotations[annTitle] == filename {
			return &m.Layers[i]
		}
	}
	return nil
}

func layerOf(f store.PackageFile) descriptor {
	return descriptor{MediaType: f.MediaType, Digest: f.Digest, Size: f.Size, Annotations: map[string]string{
		annTitle: f.Filename, annCreated: f.CreatedAt, annCreatedBy: f.CreatedBy,
		annSHA1: f.SHA1, annMD5: f.MD5, annSHA512: f.SHA512,
	}}
}

// indexRow is what the index holds about a layer; the checksums travel in
// its annotations so rebuilding the index never re-reads the files.
func (m *manifest) indexRow(format reference.PackageFormat, name, repo string, l descriptor, metadata string) store.PackageFile {
	return store.PackageFile{
		Format: string(format), Name: name, Repo: repo, Version: m.Annotations[annVersion],
		Filename: l.Annotations[annTitle], MediaType: l.MediaType, Digest: l.Digest, Size: l.Size,
		SHA1: l.Annotations[annSHA1], MD5: l.Annotations[annMD5], SHA512: l.Annotations[annSHA512],
		Metadata: metadata, CreatedBy: l.Annotations[annCreatedBy], CreatedAt: l.Annotations[annCreated],
	}
}

func digestOf(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func reader(content []byte) *bytes.Reader { return bytes.NewReader(content) }
