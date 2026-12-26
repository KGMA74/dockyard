package packages

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"dockyard/internal/reference"
	"dockyard/internal/store"
)

// Go has no publish command either: a version is the zip a module proxy
// serves, sent to the address it is then downloaded from. The protocol is
// that of `go help goproxy`.

// GoMetadata is what is kept of a module's version.
type GoMetadata struct {
	Module  string `json:"module"`
	Version string `json:"version"`
	Mod     string `json:"mod"` // the text of go.mod
}

type goInfo struct {
	Version string
	Time    time.Time
}

// goFiles returns the module's versions. Two paths that differ only by case
// share a repository, and go tells them apart.
func (h *Handler) goFiles(p reference.PackagePath) ([]store.PackageFile, error) {
	files, err := h.svc.db.PackageFiles(p.Repo)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 || files[0].Name != p.Name {
		return nil, ErrNotFound
	}
	return files, nil
}

func (h *Handler) goDocument(w http.ResponseWriter, p reference.PackagePath) error {
	files, err := h.goFiles(p)
	if err != nil {
		return err
	}
	versions, byVersion := make([]string, 0, len(files)), map[string]store.PackageFile{}
	for _, f := range files {
		versions, byVersion[f.Version] = append(versions, f.Version), f
	}
	if p.Route == reference.GoList {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, strings.Join(versions, "\n")+"\n")
		return nil
	}
	if p.Route == reference.GoLatest {
		p.Version = highestVersion(string(p.Format), versions)
	}
	f, ok := byVersion[p.Version]
	if !ok {
		return ErrNotFound
	}
	if p.Route == reference.GoMod {
		var meta GoMetadata
		if err := json.Unmarshal([]byte(f.Metadata), &meta); err != nil {
			return fmt.Errorf("%s:%s: module description: %w", f.Repo, f.Version, err)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, meta.Mod)
		return nil
	}
	published, err := time.Parse(timeFormat, f.CreatedAt)
	if err != nil {
		return err
	}
	writeJSON(w, goInfo{Version: f.Version, Time: published})
	return nil
}

func (h *Handler) goZip(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	if _, err := h.goFiles(p); err != nil {
		return err
	}
	return h.serveFile(w, r, p)
}

var reGoModule = regexp.MustCompile(`(?m)^[ \t]*module[ \t]+"?([^\s"]+)"?[ \t]*(?://.*)?\r?$`)

func (h *Handler) goPublish(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	if files, err := h.svc.db.PackageFiles(p.Repo); err != nil {
		return err
	} else if len(files) > 0 && files[0].Name != p.Name {
		return badRequest{fmt.Errorf("this module is published as %s: keep the same capitals", files[0].Name)}
	}
	content, archive, done, err := h.receiveZip(w, r)
	if err != nil {
		return err
	}
	defer done()
	prefix := p.Name + "@" + p.Version + "/"
	mod := "module " + p.Name + "\n" // what go assumes without a go.mod
	for _, f := range archive.File {
		name, ok := strings.CutPrefix(f.Name, prefix)
		if !ok || name == "" {
			return badRequest{fmt.Errorf("every file of the archive must be under %s: build it with dockyard-cli libraries publish", prefix)}
		}
		if name != "go.mod" {
			continue
		}
		raw, err := readZipped(f)
		if err != nil {
			return err
		}
		mod = string(raw)
		if m := reGoModule.FindStringSubmatch(mod); m == nil || m[1] != p.Name {
			return badRequest{fmt.Errorf("go.mod is not that of %s", p.Name)}
		}
	}
	if len(archive.File) == 0 {
		return badRequest{errors.New("the archive is empty")}
	}
	metadata, err := json.Marshal(GoMetadata{Module: p.Name, Version: p.Version, Mod: mod})
	if err != nil {
		return err
	}
	return h.addZip(w, r, p, content, metadata)
}

// addZip publishes a version made of one archive.
func (h *Handler) addZip(w http.ResponseWriter, r *http.Request, p reference.PackagePath, content *os.File, metadata []byte) error {
	created, err := h.svc.AddFile(File{
		Format: p.Format, Name: p.Name, Repo: p.Repo, Version: p.Version,
		Filename: p.Filename, MediaType: "application/zip", Actor: actor(r), Metadata: metadata,
	}, content)
	h.recordPublish(r, p, p.Version, created, err)
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusCreated)
	return nil
}
