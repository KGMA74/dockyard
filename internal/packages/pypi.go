package packages

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"slices"
	"strings"

	"dockyard/internal/auth"
	"dockyard/internal/pypi"
	"dockyard/internal/reference"
	"dockyard/internal/store"
)

// PypiMetadata is what is kept of the form sent with each file: what the
// index publishes and what the scanner reads.
type PypiMetadata struct {
	Name           string   `json:"name"`
	Version        string   `json:"version"`
	Summary        string   `json:"summary,omitempty"`
	RequiresPython string   `json:"requires_python,omitempty"`
	RequiresDist   []string `json:"requires_dist,omitempty"`
}

const (
	// maxPypiForm bounds what surrounds the file; the README is in it.
	maxPypiForm = 8 << 20
	// maxPypiField bounds one field kept in memory.
	maxPypiField = 64 << 10
	maxPypiDeps  = 2000
)

// pypiUpload receives one file from `twine upload` or `uv publish`: a form
// whose fields describe the package and whose "content" is the file.
func (h *Handler) pypiUpload(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxBytes+maxPypiForm)
	form, err := r.MultipartReader()
	if err != nil {
		return badRequest{fmt.Errorf("upload with twine or uv publish: %w", err)}
	}
	// The file may come before the fields that name it.
	content, err := os.CreateTemp(h.svc.tmpDir, "pypi-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = content.Close()
		_ = os.Remove(content.Name())
	}()

	var meta PypiMetadata
	var filename, action, wantSHA256 string
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return clientError(err)
		}
		var into *string
		switch part.FormName() {
		case "content":
			if filename != "" {
				return badRequest{errors.New("send one file at a time")}
			}
			if filename = part.FileName(); filename == "" {
				return badRequest{reference.ErrPypiFilename}
			}
			n, err := io.Copy(content, io.LimitReader(part, h.maxBytes+1))
			if err != nil {
				return clientError(err)
			}
			if n > h.maxBytes {
				return &http.MaxBytesError{Limit: h.maxBytes}
			}
			continue
		case ":action":
			into = &action
		case "name":
			into = &meta.Name
		case "version":
			into = &meta.Version
		case "summary":
			into = &meta.Summary
		case "requires_python":
			into = &meta.RequiresPython
		case "sha256_digest":
			into = &wantSHA256
		case "requires_dist":
			value, err := pypiField(part)
			if err != nil {
				return err
			}
			if meta.RequiresDist = append(meta.RequiresDist, value); len(meta.RequiresDist) > maxPypiDeps {
				return badRequest{errors.New("too many requires_dist")}
			}
			continue
		default: // README, classifiers…
			if _, err := io.Copy(io.Discard, part); err != nil {
				return clientError(err)
			}
			continue
		}
		if *into, err = pypiField(part); err != nil {
			return err
		}
	}

	if action != "" && action != "file_upload" {
		return badRequest{fmt.Errorf("unsupported action %q: only uploads are", action)}
	}
	if filename == "" {
		return badRequest{errors.New("the form holds no file")}
	}
	if p.Repo, err = reference.PypiRepo(meta.Name); err != nil {
		return badRequest{err}
	}
	p.Name = reference.PypiName(meta.Name)
	if err := h.mayPush(r, p.Repo); err != nil {
		return err
	}
	if err := reference.CheckPypiVersion(meta.Version); err != nil {
		return badRequest{err}
	}
	if err := reference.CheckPypiFilename(filename, p.Name, meta.Version); err != nil {
		return badRequest{err}
	}
	meta.Name = p.Name
	metadata, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if _, err := content.Seek(0, io.SeekStart); err != nil {
		return err
	}
	created, err := h.svc.AddFile(File{
		Format: p.Format, Name: p.Name, Repo: p.Repo, Version: meta.Version,
		Filename: filename, MediaType: "application/octet-stream",
		Actor: actor(r), Metadata: metadata, SHA256: strings.ToLower(wantSHA256),
	}, content)
	h.recordPublish(r, p, meta.Version, created, err)
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusOK)
	return nil
}

func pypiField(part *multipart.Part) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(part, maxPypiField+1))
	if err != nil {
		return "", clientError(err)
	}
	if len(raw) > maxPypiField {
		return "", badRequest{fmt.Errorf("the field %q is too long", part.FormName())}
	}
	return string(raw), nil
}

// clientError blames the request for a body that cannot be read, but keeps
// "too large" as it is.
func clientError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return err
	}
	return badRequest{fmt.Errorf("unreadable form: %w", err)}
}

// mayPush checks the rights on a library named in the body: the middleware
// has only seen the path, and let any account that may publish through.
func (h *Handler) mayPush(r *http.Request, repo string) error {
	p, ok := auth.PrincipalFromRequest(r)
	if !ok || !auth.Authorize(p, auth.ActionPush, repo) {
		return forbidden{fmt.Errorf("%s is not allowed to push %s", p.Username, repo)}
	}
	return nil
}

// pypiProject lists a project's files, as pip and uv read it.
func (h *Handler) pypiProject(w http.ResponseWriter, r *http.Request, p reference.PackagePath) error {
	files, err := h.svc.db.PackageFiles(p.Repo)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return ErrNotFound
	}
	out := pypi.Project{Name: p.Name, Versions: []string{}, Files: make([]pypi.File, 0, len(files))}
	for _, f := range files {
		var meta PypiMetadata
		if err := json.Unmarshal([]byte(f.Metadata), &meta); err != nil {
			return fmt.Errorf("%s:%s: metadata: %w", f.Repo, f.Version, err)
		}
		if !slices.Contains(out.Versions, f.Version) {
			out.Versions = append(out.Versions, f.Version)
		}
		out.Files = append(out.Files, pypi.File{
			Filename: f.Filename, URL: h.publicURL + "/pypi/files/" + p.Name + "/" + f.Version + "/" + f.Filename,
			Hashes: map[string]string{"sha256": strings.TrimPrefix(f.Digest, "sha256:")}, Size: f.Size,
			RequiresPython: meta.RequiresPython, UploadTime: f.CreatedAt,
		})
	}
	return pypi.Write(w, r, out)
}

// pypiDocument picks the file whose metadata speaks for the version: a wheel
// states its dependencies for certain, a source archive may leave them out.
func pypiDocument(files []store.PackageFile) string {
	doc := ""
	for _, f := range files {
		if strings.HasSuffix(f.Filename, ".whl") {
			return f.Metadata
		}
		doc = f.Metadata
	}
	return doc
}
