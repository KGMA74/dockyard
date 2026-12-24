package packages

import (
	"errors"
	"io"
	"strings"
)

// maxManifestDoc bounds a POM or package.json read in memory.
const maxManifestDoc = 8 << 20

// DependencyDocument returns what a version declares it depends on: its POM,
// or its package.json. The vulnerability scanner reads it.
func (s *Service) DependencyDocument(repo, version string) ([]byte, error) {
	files, err := s.db.PackageFiles(repo)
	if err != nil {
		return nil, err
	}
	found := false
	for _, f := range files {
		if f.Version != version {
			continue
		}
		found = true
		if f.Metadata != "" {
			return []byte(f.Metadata), nil
		}
		if strings.HasSuffix(f.Filename, ".pom") {
			rc, _, err := s.backend.GetBlob(f.Digest)
			if err != nil {
				return nil, err
			}
			defer func() { _ = rc.Close() }()
			return io.ReadAll(io.LimitReader(rc, maxManifestDoc))
		}
	}
	if !found {
		return nil, ErrNotFound
	}
	return nil, errors.New("this version was published without a POM")
}
