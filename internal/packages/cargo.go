package packages

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"dockyard/internal/auth"
	"dockyard/internal/reference"
)

const (
	maxCrateJSON  = 4 << 20
	cargoYankTag  = "yanked-" // + version: a tag on the version, like an npm dist-tag
	cargoIndexV2  = 2
	cargoMimeType = "application/gzip"
)

// CargoDep is a dependency as a sparse index lists it.
type CargoDep struct {
	Name            string   `json:"name"`
	Req             string   `json:"req"`
	Features        []string `json:"features"`
	Optional        bool     `json:"optional"`
	DefaultFeatures bool     `json:"default_features"`
	Target          *string  `json:"target"`
	Kind            string   `json:"kind"`
	Registry        *string  `json:"registry"`
	Package         *string  `json:"package,omitempty"`
}

// CargoEntry is one line of a crate's index page: one version.
type CargoEntry struct {
	Name        string              `json:"name"`
	Vers        string              `json:"vers"`
	Deps        []CargoDep          `json:"deps"`
	Cksum       string              `json:"cksum"`
	Features    map[string][]string `json:"features"`
	Features2   map[string][]string `json:"features2,omitempty"`
	Yanked      bool                `json:"yanked"`
	Links       *string             `json:"links"`
	V           int                 `json:"v,omitempty"`
	RustVersion *string             `json:"rust_version,omitempty"`
	// Description is for `cargo search`; the index leaves it out.
	Description string `json:"description,omitempty"`
}

// cargoManifest is the JSON `cargo publish` sends before the archive. It
// names some fields differently from the index.
type cargoManifest struct {
	Name string `json:"name"`
	Vers string `json:"vers"`
	Deps []struct {
		Name            string   `json:"name"`
		VersionReq      string   `json:"version_req"`
		Features        []string `json:"features"`
		Optional        bool     `json:"optional"`
		DefaultFeatures bool     `json:"default_features"`
		Target          *string  `json:"target"`
		Kind            string   `json:"kind"`
		Registry        *string  `json:"registry"`
		ExplicitName    *string  `json:"explicit_name_in_toml"`
	} `json:"deps"`
	Features    map[string][]string `json:"features"`
	Links       *string             `json:"links"`
	RustVersion *string             `json:"rust_version"`
	Description *string             `json:"description"`
}

func (m cargoManifest) entry() CargoEntry {
	e := CargoEntry{Name: m.Name, Vers: m.Vers, Deps: []CargoDep{}, Features: map[string][]string{}, Links: m.Links, RustVersion: m.RustVersion}
	if m.Description != nil {
		e.Description = *m.Description
	}
	for _, d := range m.Deps {
		dep := CargoDep{Name: d.Name, Req: d.VersionReq, Features: d.Features, Optional: d.Optional,
			DefaultFeatures: d.DefaultFeatures, Target: d.Target, Kind: d.Kind, Registry: d.Registry}
		if dep.Features == nil {
			dep.Features = []string{}
		}
		if d.ExplicitName != nil { // renamed in Cargo.toml
			name := d.Name
			dep.Name, dep.Package = *d.ExplicitName, &name
		}
		e.Deps = append(e.Deps, dep)
	}
	for name, values := range m.Features {
		// Older cargos cannot read these two forms: they go apart, and "v"
		// tells those cargos to skip the version.
		modern := false
		for _, v := range values {
			modern = modern || strings.HasPrefix(v, "dep:") || strings.Contains(v, "?/")
		}
		if !modern {
			e.Features[name] = values
			continue
		}
		if e.Features2 == nil {
			e.Features2 = map[string][]string{}
		}
		e.Features2[name], e.V = values, cargoIndexV2
	}
	return e
}

func (h *Handler) cargoConfig(w http.ResponseWriter) {
	writeJSON(w, map[string]any{
		"dl": h.publicURL + "/cargo/api/v1/crates", "api": h.publicURL + "/cargo", "auth-required": true,
	})
}

// cargoPublish reads what `cargo publish` sends: the length of a JSON
// document, the document, the length of the archive, the archive.
func (h *Handler) cargoPublish(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	body := http.MaxBytesReader(w, r.Body, h.maxBytes+maxCrateJSON+8)
	size, err := cargoLength(body)
	if err != nil {
		return err
	}
	if size > maxCrateJSON {
		return badRequest{errors.New("the crate's description is too long")}
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(body, raw); err != nil {
		return badRequest{fmt.Errorf("truncated crate: %w", err)}
	}
	var m cargoManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return badRequest{fmt.Errorf("unreadable crate description: %w", err)}
	}
	if p.Repo, err = reference.CargoRepo(m.Name); err != nil {
		return badRequest{err}
	}
	p.Name = m.Name
	if err := h.mayPush(r, p.Repo); err != nil {
		return err
	}
	if err := reference.CheckCrateVersion(m.Vers); err != nil {
		return badRequest{err}
	}
	metadata, err := json.Marshal(m.entry())
	if err != nil {
		return err
	}
	if size, err = cargoLength(body); err != nil {
		return err
	}
	if size > h.maxBytes {
		return &http.MaxBytesError{Limit: h.maxBytes}
	}
	created, err := h.svc.AddFile(File{
		Format: p.Format, Name: p.Name, Repo: p.Repo, Version: m.Vers,
		Filename: reference.CrateFilename(p.Name, m.Vers), MediaType: cargoMimeType,
		Actor: actor(r), Metadata: metadata, Size: size,
	}, io.LimitReader(body, size))
	h.recordPublish(r, p, m.Vers, created, err)
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"warnings": map[string][]string{"invalid_categories": {}, "invalid_badges": {}, "other": {}}})
	return nil
}

func cargoLength(body io.Reader) (int64, error) {
	var size uint32
	if err := binary.Read(body, binary.LittleEndian, &size); err != nil {
		return 0, badRequest{fmt.Errorf("truncated crate: %w", err)}
	}
	return int64(size), nil
}

// cargoIndex lists a crate's versions, one JSON document per line.
func (h *Handler) cargoIndex(w http.ResponseWriter, p reference.PackagePath) error {
	files, err := h.svc.db.PackageFiles(p.Repo)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return ErrNotFound
	}
	tags, err := h.svc.db.PackageTags(p.Repo)
	if err != nil {
		return err
	}
	entries := make([]CargoEntry, len(files))
	for i, f := range files {
		if err := json.Unmarshal([]byte(f.Metadata), &entries[i]); err != nil {
			return fmt.Errorf("%s:%s: index entry: %w", f.Repo, f.Version, err)
		}
		entries[i].Description = ""
		entries[i].Cksum = strings.TrimPrefix(f.Digest, "sha256:")
		_, entries[i].Yanked = tags[cargoYankTag+f.Version]
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	out := json.NewEncoder(w)
	for _, e := range entries {
		_ = out.Encode(e)
	}
	return nil
}

// cargoSearch answers `cargo search` with the crates the caller may read.
func (h *Handler) cargoSearch(w http.ResponseWriter, r *http.Request) error {
	type crate struct {
		Name        string `json:"name"`
		MaxVersion  string `json:"max_version"`
		Description string `json:"description"`
	}
	limit, err := strconv.Atoi(r.URL.Query().Get("per_page"))
	if err != nil || limit < 1 || limit > 100 {
		limit = 10
	}
	query := strings.ToLower(r.URL.Query().Get("q"))
	principal, _ := auth.PrincipalFromRequest(r)
	rows, err := h.svc.db.ListPackageVersions()
	if err != nil {
		return err
	}
	names := map[string]string{} // → repository
	for _, row := range rows {
		if row.Format == string(reference.FormatCargo) && strings.Contains(row.Name, query) &&
			auth.Authorize(principal, auth.ActionPull, row.Repo) {
			names[row.Name] = row.Repo
		}
	}
	found := []crate{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if len(found) == limit {
			break
		}
		files, err := h.svc.db.PackageFiles(names[name])
		if err != nil {
			return err
		}
		versions, about := []string{}, map[string]string{}
		for _, f := range files {
			var e CargoEntry
			if err := json.Unmarshal([]byte(f.Metadata), &e); err != nil {
				return fmt.Errorf("%s:%s: index entry: %w", f.Repo, f.Version, err)
			}
			versions, about[f.Version] = append(versions, f.Version), e.Description
		}
		latest, err := h.svc.latest(string(reference.FormatCargo), names[name], versions)
		if err != nil {
			return err
		}
		found = append(found, crate{name, latest, about[latest]})
	}
	writeJSON(w, map[string]any{"crates": found, "meta": map[string]int{"total": len(names)}})
	return nil
}

// latest is what an install without a version gets: npm's dist-tag, else the
// highest version, leaving out the crates withdrawn unless all are.
func (s *Service) latest(format, repo string, versions []string) (string, error) {
	switch format {
	case string(reference.FormatNpm):
		tags, err := s.db.PackageTags(repo)
		if err != nil || tags["latest"] != "" {
			return tags["latest"], err
		}
	case string(reference.FormatCargo):
		tags, err := s.db.PackageTags(repo)
		if err != nil {
			return "", err
		}
		live := slices.DeleteFunc(slices.Clone(versions), func(v string) bool {
			_, yanked := tags[cargoYankTag+v]
			return yanked
		})
		if len(live) > 0 {
			versions = live
		}
	}
	return highestVersion(format, versions), nil
}

// cargoYank hides a version from new projects, or shows it again. Projects
// that already lock it keep downloading it.
func (h *Handler) cargoYank(w http.ResponseWriter, p reference.PackagePath, yank bool) error {
	if _, err := h.svc.db.PackageFileByName(p.Repo, p.Version, p.Filename); err != nil {
		return err
	}
	var err error
	if yank {
		err = h.svc.setTag(p.Format, p.Repo, cargoYankTag+p.Version, p.Version)
	} else {
		err = h.svc.DeleteDistTag(p.Repo, cargoYankTag+p.Version)
	}
	if err != nil {
		return err
	}
	writeJSON(w, map[string]bool{"ok": true})
	return nil
}
