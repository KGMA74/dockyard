package store

import (
	"database/sql"
	"errors"
	"strings"
)

var ErrPackageNotFound = errors.New("library version not found")

// PackageFile is one file of one version of a library.
type PackageFile struct {
	Format    string `json:"-"`
	Name      string `json:"-"`
	Repo      string `json:"-"`
	Version   string `json:"-"`
	Filename  string `json:"filename"`
	MediaType string `json:"media_type"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size_bytes"`
	SHA1      string `json:"sha1"`
	MD5       string `json:"-"`
	SHA512    string `json:"sha512"`
	Metadata  string `json:"-"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
}

// PackageTag is an npm dist-tag.
type PackageTag struct {
	Repo    string
	Tag     string
	Version string
}

const packageColumns = `format, name, repo, version, filename, media_type, digest, size, sha1, md5, sha512, metadata, created_by, created_at`

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func putPackageFile(db execer, f PackageFile) error {
	_, err := db.Exec(`INSERT INTO package_files (`+packageColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repo, version, filename) DO UPDATE SET
			media_type = excluded.media_type, digest = excluded.digest, size = excluded.size,
			sha1 = excluded.sha1, md5 = excluded.md5, sha512 = excluded.sha512,
			metadata = excluded.metadata, created_by = excluded.created_by, created_at = excluded.created_at`,
		f.Format, f.Name, f.Repo, f.Version, f.Filename, f.MediaType, f.Digest, f.Size,
		f.SHA1, f.MD5, f.SHA512, f.Metadata, f.CreatedBy, f.CreatedAt)
	return err
}

func putPackageTag(db execer, t PackageTag) error {
	_, err := db.Exec(`INSERT INTO package_tags (repo, tag, version) VALUES (?, ?, ?)
		ON CONFLICT(repo, tag) DO UPDATE SET version = excluded.version`, t.Repo, t.Tag, t.Version)
	return err
}

// PutPackageFile adds or refreshes one file of the index.
func (s *Store) PutPackageFile(f PackageFile) error { return putPackageFile(s.db, f) }

// PutPackageTag points an npm dist-tag at a version.
func (s *Store) PutPackageTag(t PackageTag) error { return putPackageTag(s.db, t) }

func (s *Store) DeletePackageTag(repo, tag string) error {
	_, err := s.db.Exec(`DELETE FROM package_tags WHERE repo = ? AND tag = ?`, repo, tag)
	return err
}

// PackageFileByName returns one file. An empty version matches any: npm
// tarball URLs carry the file name only, which is unique within a package.
func (s *Store) PackageFileByName(repo, version, filename string) (*PackageFile, error) {
	files, err := s.packageFiles(`WHERE repo = ? AND (? = '' OR version = ?) AND filename = ? LIMIT 1`,
		repo, version, version, filename)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, ErrPackageNotFound
	}
	return &files[0], nil
}

// PackageFiles returns every file of a library, oldest first.
func (s *Store) PackageFiles(repo string) ([]PackageFile, error) {
	return s.packageFiles(`WHERE repo = ? ORDER BY created_at, id`, repo)
}

func (s *Store) packageFiles(where string, args ...any) ([]PackageFile, error) {
	rows, err := s.db.Query(`SELECT `+packageColumns+` FROM package_files `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PackageFile
	for rows.Next() {
		var f PackageFile
		if err := rows.Scan(&f.Format, &f.Name, &f.Repo, &f.Version, &f.Filename, &f.MediaType, &f.Digest, &f.Size,
			&f.SHA1, &f.MD5, &f.SHA512, &f.Metadata, &f.CreatedBy, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PackageTags returns a library's dist-tags, tag → version.
func (s *Store) PackageTags(repo string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT tag, version FROM package_tags WHERE repo = ?`, repo)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var tag, version string
		if err := rows.Scan(&tag, &version); err != nil {
			return nil, err
		}
		out[tag] = version
	}
	return out, rows.Err()
}

// PackageVersionRow summarises one version, for listings.
type PackageVersionRow struct {
	Format, Name, Repo, Version string
	Size                        int64
	CreatedAt                   string
}

// ListPackageVersions returns every version of every library.
func (s *Store) ListPackageVersions() ([]PackageVersionRow, error) {
	rows, err := s.db.Query(`SELECT format, name, repo, version, SUM(size), MIN(created_at)
		FROM package_files GROUP BY repo, version ORDER BY name, format`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PackageVersionRow
	for rows.Next() {
		var v PackageVersionRow
		if err := rows.Scan(&v.Format, &v.Name, &v.Repo, &v.Version, &v.Size, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeletePackageVersion forgets a version and the dist-tags pointing at it.
func (s *Store) DeletePackageVersion(repo, version string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM package_files WHERE repo = ? AND version = ?`, repo, version); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM package_tags WHERE repo = ? AND version = ?`, repo, version); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplacePackages swaps the whole index for one rebuilt from storage.
func (s *Store) ReplacePackages(files []PackageFile, tags []PackageTag) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range []string{"package_files", "package_tags"} {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := putPackageFile(tx, f); err != nil {
			return err
		}
	}
	for _, t := range tags {
		if err := putPackageTag(tx, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HasPackage tells whether a library is published here. For a scoped npm
// package, any library of the scope counts: a scope belongs to one owner.
func (s *Store) HasPackage(format, name string) (bool, error) {
	query, arg := `SELECT EXISTS (SELECT 1 FROM package_files WHERE format = ? AND name = ?)`, name
	if scope, _, scoped := strings.Cut(name, "/"); format == "npm" && scoped {
		query = `SELECT EXISTS (SELECT 1 FROM package_files WHERE format = ? AND substr(name, 1, length(?2)) = ?2)`
		arg = scope + "/"
	}
	var found bool
	err := s.db.QueryRow(query, format, arg).Scan(&found)
	return found, err
}
