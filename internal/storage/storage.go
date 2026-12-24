package storage

import (
	"io"
	"time"

	"dockyard/internal/reference"
)

// Backend is the common interface for all storage backends.
type Backend interface {
	// Blobs
	PutBlob(digest string, content io.Reader, size int64) error
	GetBlob(digest string) (io.ReadCloser, int64, error)
	BlobExists(digest string) (bool, error)
	DeleteBlob(digest string) error

	// Chunked uploads
	InitUpload(uuid string) error
	AppendUpload(uuid string, content io.Reader) error
	CommitUpload(uuid, digest string) error
	DeleteUpload(uuid string) error
	GetUploadSize(uuid string) (int64, error)

	// Manifests
	PutManifest(name, reference, digest string, content []byte) error
	GetManifest(name, reference string) ([]byte, string, error)
	DeleteManifest(name, digest string) error
	ManifestExists(name, reference string) (bool, error)

	// Catalog
	ListRepositories() ([]string, error)
	ListTags(name string) ([]string, error)
	DeleteRepository(name string) error

	// TagPushedAt returns when a tag was last (re)pointed at a manifest — i.e.
	// the last time `docker push` wrote this tag, used to sort/display recency.
	TagPushedAt(name, tag string) (time.Time, error)

	// Stats
	Stats() (StorageStats, error)
}

// ManifestEditor is implemented by backends that can remove a tag and a
// manifest separately. DeleteManifest removes both together, which is what
// the registry protocol wants but not what replacing a library's manifest
// (new content, same tag) or dropping an npm dist-tag needs.
type ManifestEditor interface {
	// DeleteTag removes one tag and leaves the manifest it points at.
	DeleteTag(name, tag string) error
	// DropManifest removes a manifest no tag points at any more.
	DropManifest(name, digest string) error
}

// ImageRepositories drops the repositories that hold libraries (pkg/…) from
// a listing: they are browsed on their own page, not as images.
func ImageRepositories(repos []string) []string {
	images := make([]string, 0, len(repos))
	for _, repo := range repos {
		if !reference.IsPackageRepo(repo) {
			images = append(images, repo)
		}
	}
	return images
}

type StorageStats struct {
	TotalSize int64
	BlobCount int
	RepoCount int // images only, libraries excluded
}
