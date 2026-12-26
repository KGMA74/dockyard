// Package packages stores and serves libraries (Maven, npm, PyPI, Cargo, Composer, Go) next to the
// Docker images: one OCI manifest per version, in a repository under pkg/.
// See manifest.go for the storage format and LIBRARIES.md for its use.
package packages

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"dockyard/internal/events"
	"dockyard/internal/reference"
	"dockyard/internal/storage"
	"dockyard/internal/store"
)

var (
	// ErrImmutable: a published file never changes. Rebuilding a version
	// under people's feet is what lockfiles and caches cannot survive.
	ErrImmutable = errors.New("this version is already published with different content: publish a new version")
	ErrNotFound  = store.ErrPackageNotFound
)

const timeFormat = "2006-01-02T15:04:05.000Z"

// Backend is what storing libraries needs from a storage backend. Both the
// local and the S3 backend provide it.
type Backend interface {
	storage.Backend
	storage.ManifestEditor
}

type Service struct {
	backend Backend
	db      *store.Store
	hub     *events.Hub
	tmpDir  string

	// repos serializes writes to one library. In memory, so it holds for a
	// single replica, which is all Dockyard supports (its SQLite too).
	repos keyedMutex
	// rebuild is held for writing while the index is rebuilt from storage.
	rebuild sync.RWMutex
}

// New prepares the service. tmpDir receives uploads while they are hashed;
// it belongs to the service, which empties it.
func New(backend Backend, db *store.Store, hub *events.Hub, tmpDir string) (*Service, error) {
	if err := os.RemoveAll(tmpDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		return nil, err
	}
	return &Service{backend: backend, db: db, hub: hub, tmpDir: tmpDir}, nil
}

// File describes a file being published.
type File struct {
	Format    reference.PackageFormat
	Name      string // bf.kgmadev:thil-starter
	Repo      string // pkg/maven/bf/kgmadev/thil-starter
	Version   string
	Filename  string
	MediaType string
	Actor     string
	Metadata  []byte // package.json for npm, composer.json for Composer, else see
	// PypiMetadata, CargoEntry and GoMetadata
	// What the client announced, checked when set.
	SHA256 string
	Size   int64
}

// AddFile stores one file of a version. Sending the same content again
// changes nothing; different content is ErrImmutable. created reports
// whether this file started a new version.
func (s *Service) AddFile(f File, content io.Reader) (created bool, err error) {
	tmp, row, err := s.receive(content)
	if err != nil {
		return false, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	if (f.SHA256 != "" && "sha256:"+f.SHA256 != row.Digest) || (f.Size != 0 && f.Size != row.Size) {
		return false, badRequest{errors.New("the file does not match its announced size or checksum: send it again")}
	}
	row.Format, row.Name, row.Repo, row.Version = string(f.Format), f.Name, f.Repo, f.Version
	row.Filename, row.MediaType, row.Metadata = f.Filename, f.MediaType, string(f.Metadata)
	row.CreatedBy, row.CreatedAt = f.Actor, time.Now().UTC().Format(timeFormat)

	s.rebuild.RLock()
	defer s.rebuild.RUnlock()
	defer s.repos.lock(f.Repo)()

	m, oldDigest, err := s.version(f.Format, f.Repo, f.Version)
	if err != nil {
		return false, err
	}
	created = m == nil
	if created {
		m = newManifest(f.Format, f.Name, f.Version)
	} else if existing := m.file(f.Filename); existing != nil {
		if existing.Digest != row.Digest {
			return false, ErrImmutable
		}
		// Already there. Refresh the index: a crash between the manifest
		// and the index is repaired by publishing again. The description
		// stays the published one, whatever comes with the file this time.
		metadata, err := s.metadata(m, f.Format)
		if err != nil {
			return false, err
		}
		return false, s.db.PutPackageFile(m.indexRow(f.Format, f.Name, f.Repo, *existing, metadata))
	}

	if err := s.reserveQuota(f, row.Size); err != nil {
		return false, err
	}
	if err := s.backend.PutBlob(row.Digest, tmp, row.Size); err != nil {
		return false, err
	}
	// A version has one description. For Python a wheel's is the reliable
	// one: a source archive sent later does not replace it.
	if created || f.Format != reference.FormatPypi || strings.HasSuffix(f.Filename, ".whl") {
		config, configType := emptyConfig, emptyMediaType
		if len(f.Metadata) > 0 {
			config, configType = f.Metadata, metadataType(f.Format)
		}
		m.Config = descriptor{MediaType: configType, Digest: digestOf(config), Size: int64(len(config))}
		if err := s.backend.PutBlob(m.Config.Digest, reader(config), m.Config.Size); err != nil {
			return false, err
		}
	}
	m.Layers = append(m.Layers, layerOf(row))
	raw, digest, err := m.encode()
	if err != nil {
		return false, err
	}
	if err := s.backend.PutManifest(f.Repo, f.Version, digest, raw); err != nil {
		return false, err
	}
	if oldDigest != "" && oldDigest != digest {
		// The tag moved on; without this, one stale manifest per file.
		if err := s.backend.DropManifest(f.Repo, oldDigest); err != nil {
			slog.Warn("packages: stale manifest left behind", "repo", f.Repo, "digest", oldDigest, "err", err)
		}
	}
	if err := s.db.PutPackageFile(row); err != nil {
		return false, err
	}
	if created && s.hub != nil {
		s.hub.Publish(events.Event{Type: "package", Name: f.Name, Repo: f.Repo, Tag: f.Version, Actor: f.Actor})
	}
	return created, nil
}

// receive copies an upload to a temporary file, hashing it on the way, and
// returns that file rewound.
func (s *Service) receive(content io.Reader) (*os.File, store.PackageFile, error) {
	var row store.PackageFile
	tmp, err := os.CreateTemp(s.tmpDir, "upload-*")
	if err != nil {
		return nil, row, err
	}
	h256, h1, h5, h512 := sha256.New(), sha1.New(), md5.New(), sha512.New()
	row.Size, err = io.Copy(io.MultiWriter(tmp, h256, h1, h5, h512), content)
	if err == nil {
		_, err = tmp.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, row, err
	}
	row.Digest = "sha256:" + hex.EncodeToString(h256.Sum(nil))
	row.SHA1 = hex.EncodeToString(h1.Sum(nil))
	row.MD5 = hex.EncodeToString(h5.Sum(nil))
	row.SHA512 = hex.EncodeToString(h512.Sum(nil))
	return tmp, row, nil
}

// version reads a version's manifest; nil when there is none. An unreadable
// manifest is an error, never "none": starting over would drop its files.
func (s *Service) version(format reference.PackageFormat, repo, version string) (*manifest, string, error) {
	exists, err := s.backend.ManifestExists(repo, version)
	if err != nil || !exists {
		return nil, "", err
	}
	raw, digest, err := s.backend.GetManifest(repo, version)
	if err != nil {
		return nil, "", err
	}
	m, err := parseManifest(raw, format)
	if err != nil {
		return nil, "", fmt.Errorf("%s:%s: %w", repo, version, err)
	}
	return m, digest, nil
}

func (s *Service) reserveQuota(f File, size int64) error {
	scopes := []store.QuotaScope{{Type: "repo", Value: f.Repo}, {Type: "user", Value: f.Actor}}
	blocked, warnings, err := s.db.ReserveQuota(size, scopes...)
	if err != nil {
		return err
	}
	if blocked != nil {
		return blocked
	}
	if s.hub != nil {
		for _, w := range warnings {
			s.hub.Publish(events.Event{Type: "quota_warning", Name: w.ScopeType + ":" + w.ScopeValue,
				Tag: fmt.Sprintf("%d%%", w.Percent), Actor: f.Actor})
		}
	}
	return nil
}

// Open returns a file's index entry and its content.
func (s *Service) Open(repo, version, filename string) (*store.PackageFile, io.ReadCloser, error) {
	f, err := s.db.PackageFileByName(repo, version, filename)
	if err != nil {
		return nil, nil, err
	}
	rc, _, err := s.backend.GetBlob(f.Digest)
	return f, rc, err
}

// SetDistTag points an npm dist-tag at a published version.
func (s *Service) SetDistTag(repo, tag, version string) error {
	return s.setTag(reference.FormatNpm, repo, tag, version)
}

func (s *Service) setTag(format reference.PackageFormat, repo, tag, version string) error {
	if !reference.ValidDistTag(tag) {
		return fmt.Errorf("invalid dist-tag %q: it must not look like a version", tag)
	}
	s.rebuild.RLock()
	defer s.rebuild.RUnlock()
	defer s.repos.lock(repo)()
	if reference.CheckPackageVersion(version) != nil {
		return ErrNotFound
	}
	m, digest, err := s.version(format, repo, version)
	if err != nil {
		return err
	}
	if m == nil || m.Annotations[annVersion] != version { // "version" was a dist-tag
		return ErrNotFound
	}
	raw, _, err := s.backend.GetManifest(repo, digest)
	if err != nil {
		return err
	}
	if err := s.backend.PutManifest(repo, tag, digest, raw); err != nil {
		return err
	}
	return s.db.PutPackageTag(store.PackageTag{Repo: repo, Tag: tag, Version: version})
}

func (s *Service) DeleteDistTag(repo, tag string) error {
	if !reference.ValidDistTag(tag) {
		return ErrNotFound
	}
	s.rebuild.RLock()
	defer s.rebuild.RUnlock()
	defer s.repos.lock(repo)()
	if err := s.backend.DeleteTag(repo, tag); err != nil {
		return err
	}
	return s.db.DeletePackageTag(repo, tag)
}

// DeleteVersion removes a version and its dist-tags. The files themselves go
// at the next garbage collection, as with images.
func (s *Service) DeleteVersion(repo, version string) error {
	format, _, ok := reference.PackageFromRepo(repo)
	if !ok {
		return ErrNotFound
	}
	s.rebuild.RLock()
	defer s.rebuild.RUnlock()
	defer s.repos.lock(repo)()

	files, err := s.db.PackageFiles(repo)
	if err != nil {
		return err
	}
	found := false
	for _, f := range files {
		found = found || f.Version == version
	}
	m, digest, err := s.version(format, repo, version)
	if err != nil {
		return err
	}
	if m != nil && m.Annotations[annVersion] != version { // "version" was a dist-tag
		return ErrNotFound
	}
	if m == nil && !found {
		return ErrNotFound
	}
	if m != nil {
		if err := s.backend.DeleteManifest(repo, digest); err != nil {
			return err
		}
	}
	return s.db.DeletePackageVersion(repo, version)
}

// Reindex rebuilds the index from the manifests and returns how many
// versions it found. Any read error leaves the current index in place.
func (s *Service) Reindex() (versions int, err error) {
	s.rebuild.Lock()
	defer s.rebuild.Unlock()

	repos, err := s.backend.ListRepositories()
	if err != nil {
		return 0, err
	}
	var files []store.PackageFile
	var tags []store.PackageTag
	for _, repo := range repos {
		format, name, ok := reference.PackageFromRepo(repo)
		if !ok {
			continue
		}
		refs, err := s.backend.ListTags(repo)
		if err != nil {
			return 0, err
		}
		for _, ref := range refs {
			raw, _, err := s.backend.GetManifest(repo, ref)
			if err != nil {
				return 0, fmt.Errorf("%s:%s: %w", repo, ref, err)
			}
			m, err := parseManifest(raw, format)
			if err != nil {
				slog.Warn("packages: skipped while indexing", "repo", repo, "tag", ref, "err", err)
				continue
			}
			if version := m.Annotations[annVersion]; version != ref {
				tags = append(tags, store.PackageTag{Repo: repo, Tag: ref, Version: version})
				continue
			}
			metadata, err := s.metadata(m, format)
			if err != nil {
				return 0, fmt.Errorf("%s:%s: %w", repo, ref, err)
			}
			if title := m.Annotations[annTitle]; format == reference.FormatGo && strings.EqualFold(title, name) {
				name = title // the repository has lost its capitals
			}
			versions++
			for _, l := range m.Layers {
				files = append(files, m.indexRow(format, name, repo, l, metadata))
			}
		}
	}
	return versions, s.db.ReplacePackages(files, tags)
}

// metadata returns a version's description, "" for a format without one.
func (s *Service) metadata(m *manifest, format reference.PackageFormat) (string, error) {
	if m.Config.MediaType != metadataType(format) {
		return "", nil
	}
	return s.readBlob(m.Config.Digest)
}

func (s *Service) readBlob(digest string) (string, error) {
	rc, _, err := s.backend.GetBlob(digest)
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	raw, err := io.ReadAll(rc)
	return string(raw), err
}

// keyedMutex hands out one lock per key and forgets keys nobody holds.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyLock
}

type keyLock struct {
	mu    sync.Mutex
	users int
}

func (k *keyedMutex) lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*keyLock{}
	}
	l := k.locks[key]
	if l == nil {
		l = &keyLock{}
		k.locks[key] = l
	}
	l.users++
	k.mu.Unlock()

	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		k.mu.Lock()
		if l.users--; l.users == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}
