package scan

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"dockyard/internal/reference"
	"dockyard/internal/store"
)

// maxLayerCache is the size above which trivy's cache of analysed layers is
// dropped. It only speeds up rescans, and trivy never shrinks it.
const maxLayerCache = 512 << 20

// newImageGrace leaves the scans of images that just arrived alone.
const newImageGrace = 24 * time.Hour

// Images tells which images are still stored. Satisfied by storage.Backend.
type Images interface {
	ListRepositories() ([]string, error)
	ManifestExists(name, reference string) (bool, error)
}

// Cleanup removes the scans nothing needs any more: those of images that no
// longer exist, and, past retention, those replaced by a newer scan or
// failed. The latest successful scan of a stored image is always kept: the
// pull gate decides on it. images is nil in proxy mode, where only age counts.
func Cleanup(st *store.Store, images Images, retention time.Duration, now time.Time) (deleted int64, err error) {
	if images != nil {
		gone, err := goneImages(st, images, now.Add(-newImageGrace))
		if err != nil {
			return 0, err
		}
		if deleted, err = st.DeleteScansOfDigests(gone); err != nil {
			return deleted, err
		}
	}
	old, err := st.DeleteOldScans(now.Add(-retention))
	return deleted + old, err
}

// goneImages lists the scanned digests no repository holds. An image can
// have been scanned under one name and copied to another, and the pull gate
// looks scans up by digest alone: every repository is checked before a scan
// is given up. Any storage error stops the cleanup.
func goneImages(st *store.Store, images Images, cutoff time.Time) ([]string, error) {
	scanned, err := st.ScannedImages(cutoff)
	if err != nil {
		return nil, err
	}
	var repos []string
	var gone []string
	for _, image := range scanned {
		exists, err := images.ManifestExists(image.Name, image.Digest)
		if err != nil {
			return nil, err
		}
		if exists {
			continue
		}
		if repos == nil {
			if repos, err = images.ListRepositories(); err != nil {
				return nil, err
			}
		}
		for _, repo := range repos {
			if reference.IsPackageRepo(repo) {
				continue
			}
			if exists, err = images.ManifestExists(repo, image.Digest); err != nil {
				return nil, err
			}
			if exists {
				break
			}
		}
		if !exists {
			gone = append(gone, image.Digest)
		}
	}
	return gone, nil
}

// TrimLayerCache drops trivy's cache of analysed layers once it is large.
// It waits for a scan in progress, and leaves the databases alone.
func (d *Dispatcher) TrimLayerCache() (freed int64, err error) {
	if d.cfg.TrivyCacheDir == "" {
		return 0, nil
	}
	return d.trimLayerCache(maxLayerCache)
}

func (d *Dispatcher) trimLayerCache(limit int64) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dir := filepath.Join(d.cfg.TrivyCacheDir, "fanal")
	var size int64
	err := filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		info, err := e.Info()
		if err == nil {
			size += info.Size()
		}
		return err
	})
	if os.IsNotExist(err) || (err == nil && size <= limit) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("scan: measure trivy's layer cache: %w", err)
	}
	return size, os.RemoveAll(dir)
}

// closeInterrupted marks as failed what a previous run left "running": those
// scans would otherwise show as in progress for ever.
func closeInterrupted(st *store.Store) {
	if n, err := st.FailInterruptedScans(); err != nil {
		slog.Error("scan: could not close interrupted scans", "err", err)
	} else if n > 0 {
		slog.Warn("scan: closed scans interrupted by the last stop", "count", n)
	}
}
