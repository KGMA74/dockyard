package packages

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"dockyard/internal/reference"
)

// Composer has no publish command: Packagist reads git. Here a version is a
// zip sent to the address it is then installed from, and its composer.json
// says the rest.

// composerRootOnly lists what composer.json holds for the project itself,
// and what the repository states in its place.
var composerRootOnly = []string{"config", "scripts", "scripts-descriptions", "scripts-aliases", "repositories", "minimum-stability", "prefer-stable", "dist", "source", "version_normalized", "time"}

func (h *Handler) composerRoot(w http.ResponseWriter) {
	writeJSON(w, map[string]any{
		"packages":     []string{},
		"metadata-url": h.publicURL + "/composer/p2/%package%.json",
	})
}

// composerPackage lists a package's versions, each with its composer.json.
func (h *Handler) composerPackage(w http.ResponseWriter, p reference.PackagePath) error {
	files, err := h.svc.db.PackageFiles(p.Repo)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return ErrNotFound
	}
	versions := []map[string]any{}
	if !p.Dev { // a branch is never published here
		for _, f := range files {
			var doc map[string]any
			if err := json.Unmarshal([]byte(f.Metadata), &doc); err != nil {
				return fmt.Errorf("%s:%s: composer.json: %w", f.Repo, f.Version, err)
			}
			doc["name"], doc["version"], doc["time"] = p.Name, f.Version, f.CreatedAt
			doc["dist"] = map[string]string{
				"type": "zip", "url": h.publicURL + "/composer/files/" + p.Name + "/" + f.Version + ".zip",
				"reference": strings.TrimPrefix(f.Digest, "sha256:"), "shasum": f.SHA1,
			}
			versions = append(versions, doc)
		}
	}
	compare := versionOrder(string(p.Format))
	slices.SortFunc(versions, func(a, b map[string]any) int {
		return compare(b["version"].(string), a["version"].(string))
	})
	writeJSON(w, map[string]any{"packages": map[string]any{p.Name: versions}})
	return nil
}

func (h *Handler) composerPublish(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	content, archive, done, err := h.receiveZip(w, r)
	if err != nil {
		return err
	}
	defer done()
	doc, err := composerJSON(archive)
	if err != nil {
		return err
	}
	if name, _ := doc["name"].(string); strings.ToLower(name) != p.Name {
		return badRequest{fmt.Errorf("composer.json is that of %q, not of %s", name, p.Name)}
	}
	if version, ok := doc["version"].(string); ok && strings.TrimPrefix(version, "v") != p.Version {
		return badRequest{fmt.Errorf("composer.json says version %s, not %s: change it, or better, remove it", version, p.Version)}
	}
	for _, key := range composerRootOnly {
		delete(doc, key)
	}
	metadata, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return h.addZip(w, r, p, content, metadata)
}

// composerJSON finds composer.json at the top of the archive, or in its only
// directory as GitHub's archives have it: where Composer itself looks.
func composerJSON(archive *zip.Reader) (map[string]any, error) {
	var found *zip.File
	for _, f := range archive.File {
		if path.Base(f.Name) != "composer.json" || strings.Count(f.Name, "/") > 1 {
			continue
		}
		if found == nil || len(f.Name) < len(found.Name) {
			found = f
		}
	}
	if found == nil {
		return nil, badRequest{errors.New("the archive has no composer.json at its root")}
	}
	raw, err := readZipped(found)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, badRequest{errors.New("composer.json is not a JSON object")}
	}
	return doc, nil
}
