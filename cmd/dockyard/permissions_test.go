//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFixPermissions(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("changing owners takes root")
	}
	root := filepath.Join(t.TempDir(), "registry")
	file := filepath.Join(root, "blobs", "data")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := fixPermissions(root, containerUser); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, filepath.Dir(file), file} {
		if info, err := os.Stat(p); err != nil || !ownedBy(info, containerUser) {
			t.Errorf("%s was not handed over (%v)", p, err)
		}
	}
	if info, _ := os.Stat(outside); ownedBy(info, containerUser) {
		t.Error("a link handed over a file outside the volume")
	}
}

func TestCheckWritable(t *testing.T) {
	if err := checkWritable(filepath.Join(t.TempDir(), "new")); err != nil {
		t.Errorf("new directory: %v", err)
	}
}
