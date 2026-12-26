package packages

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

// maxArchiveDoc bounds composer.json and go.mod.
const maxArchiveDoc = 1 << 20

// receiveZip copies an uploaded zip to a temporary file to look inside it.
// The caller ends with done.
func (h *Handler) receiveZip(w http.ResponseWriter, r *http.Request) (f *os.File, archive *zip.Reader, done func(), err error) {
	if f, err = os.CreateTemp(h.svc.tmpDir, "zip-*"); err != nil {
		return nil, nil, nil, err
	}
	done = func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}
	size, err := io.Copy(f, http.MaxBytesReader(w, r.Body, h.maxBytes))
	if err == nil {
		if archive, err = zip.NewReader(f, size); err != nil {
			err = badRequest{fmt.Errorf("a zip archive is expected: %w", err)}
		}
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		done()
		return nil, nil, nil, err
	}
	return f, archive, done, nil
}

func readZipped(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, badRequest{fmt.Errorf("%s: %w", f.Name, err)}
	}
	defer func() { _ = rc.Close() }()
	raw, err := io.ReadAll(io.LimitReader(rc, maxArchiveDoc+1))
	if err != nil {
		return nil, badRequest{fmt.Errorf("%s: %w", f.Name, err)}
	}
	if len(raw) > maxArchiveDoc {
		return nil, badRequest{errors.New(f.Name + " is too large")}
	}
	return raw, nil
}
