package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"dockyard/config"
)

// containerUser is the account the image runs as (USER in the Dockerfile).
const containerUser = 65532

// fixPermissions hands a data volume written by an older image, which ran as
// root, over to the account Dockyard now runs as:
//
//	docker run --rm --user 0 -v dockyard-data:/data … dockyard fix-permissions
//
// The storage directory itself changes hands last, so its owner tells whether
// a previous run went to the end: later runs then return at once.
func fixPermissions(root string, uid int) error {
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if ownedBy(info, uid) {
		return nil
	}
	changed := 0
	err = filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		// Lchown: a link must not hand over what it points at.
		if err := os.Lchown(path, uid, uid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		changed++
		return nil
	})
	if err != nil {
		return err
	}
	if err := os.Lchown(root, uid, uid); err != nil {
		return err
	}
	slog.Info("permissions: volume handed over", "path", root, "uid", uid, "entries", changed)
	return nil
}

func runFixPermissions() {
	root := config.Load().StoragePath
	if err := fixPermissions(root, containerUser); err != nil {
		slog.Error("permissions: failed, run this command as root", "path", root, "err", err)
		os.Exit(1)
	}
}

// checkWritable stops with a usable message when the volume belongs to
// another account, instead of failing later on some file inside it.
func checkWritable(root string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return explainPermission(root, err)
	}
	probe, err := os.CreateTemp(root, ".write-test-*")
	if err != nil {
		return explainPermission(root, err)
	}
	_ = probe.Close()
	if err := os.Remove(probe.Name()); err != nil {
		return err
	}
	// A volume mounted world-writable passes the probe with a database inside
	// that only root may write.
	db := filepath.Join(root, "dockyard.db")
	f, err := os.OpenFile(db, os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return explainPermission(db, err)
	}
	return f.Close()
}

func explainPermission(path string, err error) error {
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	return fmt.Errorf("%w: Dockyard runs as user %d and cannot write %s. A volume written by an image that ran as root is converted once with: docker run --rm --user 0 -v <volume>:<mount point> -e REGISTRY_STORAGE_PATH=<path> <image> fix-permissions", err, os.Getuid(), path)
}
