package packages

import (
	"crypto/sha1"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"dockyard/internal/reference"
	"dockyard/internal/store"
)

// npmDoc is the document `npm publish` sends: the version's package.json and
// the tarball in base64, in one JSON body.
type npmDoc struct {
	Name        string                    `json:"name"`
	DistTags    map[string]string         `json:"dist-tags"`
	Versions    map[string]map[string]any `json:"versions"`
	Attachments map[string]struct {
		Data []byte `json:"data"` // encoding/json decodes the base64
	} `json:"_attachments"`
}

func (h *Handler) npmPut(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	select {
	case h.npmPublish <- struct{}{}:
		defer func() { <-h.npmPublish }()
	case <-r.Context().Done():
		return r.Context().Err()
	}

	// base64 adds a third; the rest of the document gets 4 MiB.
	limit := h.maxBytes/3*4 + 4<<20
	var doc npmDoc
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&doc); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return err
		}
		return badRequest{fmt.Errorf("unreadable npm document: %w", err)}
	}
	if doc.Name != p.Name {
		return badRequest{fmt.Errorf("the document describes %q, not %q", doc.Name, p.Name)}
	}
	if len(doc.Attachments) == 0 {
		// npm deprecate and npm unpublish also PUT the document.
		return badRequest{errors.New("only publishing is supported here: versions are deleted from the Dockyard console")}
	}
	if len(doc.Versions) != 1 {
		return badRequest{errors.New("publish exactly one version at a time")}
	}
	var version string
	var meta map[string]any
	for version, meta = range doc.Versions {
	}
	if err := reference.CheckPackageVersion(version); err != nil {
		return badRequest{err}
	}
	if version[0] < '0' || version[0] > '9' || meta == nil {
		return badRequest{reference.ErrPackageVersion}
	}
	for tag := range doc.DistTags {
		if !reference.ValidDistTag(tag) {
			return badRequest{fmt.Errorf("invalid dist-tag %q", tag)}
		}
	}
	var tarball []byte
	for name, a := range doc.Attachments {
		if strings.HasSuffix(name, ".tgz") {
			tarball = a.Data
		}
	}
	if len(tarball) == 0 {
		return badRequest{errors.New("the document holds no .tgz")}
	}
	if int64(len(tarball)) > h.maxBytes {
		return &http.MaxBytesError{Limit: h.maxBytes}
	}
	if err := checkNpmDist(meta, tarball); err != nil {
		return badRequest{err}
	}
	metadata, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	created, err := h.svc.AddFile(File{
		Format: p.Format, Name: p.Name, Repo: p.Repo, Version: version,
		Filename: npmTarballName(p.Name, version), MediaType: "application/gzip",
		Actor: actor(r), Metadata: metadata,
	}, reader(tarball))
	h.recordPublish(r, p, version, created, err)
	if err != nil {
		return err
	}
	for tag, target := range doc.DistTags {
		if err := h.svc.SetDistTag(p.Repo, tag, target); err != nil {
			return err
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, `{"ok":true}`)
	return nil
}

func npmTarballName(name, version string) string {
	return name[strings.LastIndex(name, "/")+1:] + "-" + version + ".tgz"
}

// checkNpmDist verifies the checksums npm computed against what arrived.
func checkNpmDist(meta map[string]any, tarball []byte) error {
	dist, _ := meta["dist"].(map[string]any)
	if want, ok := dist["shasum"].(string); ok && want != "" {
		if sum := sha1.Sum(tarball); !strings.EqualFold(want, hex.EncodeToString(sum[:])) {
			return errors.New("shasum does not match the tarball")
		}
	}
	if want, ok := dist["integrity"].(string); ok && strings.HasPrefix(want, "sha512-") {
		if sum := sha512.Sum512(tarball); want != "sha512-"+base64.StdEncoding.EncodeToString(sum[:]) {
			return errors.New("integrity does not match the tarball")
		}
	}
	return nil
}

// npmDocument lists a package's versions, as npm install reads it.
func (h *Handler) npmDocument(w http.ResponseWriter, p reference.PackagePath) error {
	files, err := h.svc.db.PackageFiles(p.Repo)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return ErrNotFound
	}
	tags, err := h.svc.distTags(p.Repo, files)
	if err != nil {
		return err
	}
	versions := map[string]any{}
	times := map[string]string{"created": files[0].CreatedAt, "modified": files[len(files)-1].CreatedAt}
	for _, f := range files {
		meta := map[string]any{}
		if err := json.Unmarshal([]byte(f.Metadata), &meta); err != nil {
			return fmt.Errorf("%s:%s: package.json: %w", f.Repo, f.Version, err)
		}
		dist, _ := meta["dist"].(map[string]any)
		if dist == nil {
			dist = map[string]any{}
		}
		sum, err := hex.DecodeString(f.SHA512)
		if err != nil {
			return err
		}
		// Built from the configured address, never the Host header: npm
		// stores it in lockfiles, and a forged one would send every later
		// install elsewhere.
		dist["tarball"] = h.publicURL + "/npm/" + p.Name + "/-/" + f.Filename
		dist["shasum"] = f.SHA1
		dist["integrity"] = "sha512-" + base64.StdEncoding.EncodeToString(sum)
		meta["dist"] = dist
		versions[f.Version] = meta
		times[f.Version] = f.CreatedAt
	}
	writeJSON(w, map[string]any{
		"_id": p.Name, "name": p.Name, "dist-tags": tags, "versions": versions, "time": times,
	})
	return nil
}

// distTags returns a package's dist-tags with "latest" always set: npm
// cannot install a package without one, and the version it pointed at may
// have been deleted, or everything published under --tag beta.
func (s *Service) distTags(repo string, files []store.PackageFile) (map[string]string, error) {
	tags, err := s.db.PackageTags(repo)
	if err != nil {
		return nil, err
	}
	if tags["latest"] == "" && len(files) > 0 {
		versions := make([]string, len(files))
		for i, f := range files {
			versions[i] = f.Version
		}
		tags["latest"] = highestVersion(string(reference.FormatNpm), versions)
	}
	return tags, nil
}

func (h *Handler) npmDistTags(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	switch {
	case r.Method == http.MethodGet && p.DistTag == "":
		files, err := h.svc.db.PackageFiles(p.Repo)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			return ErrNotFound
		}
		tags, err := h.svc.distTags(p.Repo, files)
		if err != nil {
			return err
		}
		writeJSON(w, tags)
		return nil
	case r.Method == http.MethodPut && p.DistTag != "":
		var version string
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&version); err != nil {
			return badRequest{errors.New("the body must be a version, as a JSON string")}
		}
		if err := h.svc.SetDistTag(p.Repo, p.DistTag, version); err != nil {
			return err
		}
	case r.Method == http.MethodDelete && p.DistTag != "":
		if err := h.svc.DeleteDistTag(p.Repo, p.DistTag); err != nil {
			return err
		}
	default:
		return badRequest{errors.New("unsupported dist-tags request")}
	}
	writeJSON(w, map[string]bool{"ok": true})
	return nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
