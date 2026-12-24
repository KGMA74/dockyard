package scan

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dockyard/internal/store"
)

type fakeImages struct {
	stored map[string]string // repository → digest
	err    error
}

func (f fakeImages) ListRepositories() ([]string, error) {
	var out []string
	for name := range f.stored {
		out = append(out, name)
	}
	return out, f.err
}

func (f fakeImages) ManifestExists(name, digest string) (bool, error) {
	return f.stored[name] == digest, f.err
}

func addScan(t *testing.T, st *store.Store, name, digest, status string, age time.Duration) int64 {
	t.Helper()
	sc, err := st.EnqueueScan(name, "v1", digest, "test")
	if err != nil {
		t.Fatal(err)
	}
	switch status {
	case "succeeded":
		err = errors.Join(
			st.RecordScanVulnerabilities(sc.ID, []store.ScanVulnerability{{ID: "CVE-1", Severity: "HIGH"}}),
			st.MarkScanSucceeded(sc.ID, 0, 1, 0, 0, 0, []byte("report"), ""))
	case "failed":
		err = st.MarkScanFailed(sc.ID, "boom")
	case "running":
		err = st.MarkScanRunning(sc.ID)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE scans SET created_at = ? WHERE id = ?`,
		time.Now().Add(-age).UTC().Format("2006-01-02T15:04:05.000Z"), sc.ID); err != nil {
		t.Fatal(err)
	}
	return sc.ID
}

func TestCleanup(t *testing.T) {
	const day = 24 * time.Hour
	st := openTestStore(t)
	images := fakeImages{stored: map[string]string{"team/app": "sha256:live", "other/copy": "sha256:copied"}}

	keep := map[string]int64{
		"latest scan of a stored image, however old": addScan(t, st, "team/app", "sha256:live", "succeeded", 90*day),
		"recent failure":               addScan(t, st, "team/app", "sha256:live", "failed", 2*day),
		"image copied to another name": addScan(t, st, "deleted/app", "sha256:copied", "succeeded", 40*day),
		"image gone but scanned today": addScan(t, st, "deleted/app", "sha256:new", "succeeded", time.Hour),
		"still queued":                 addScan(t, st, "deleted/app", "sha256:queued", "queued", 40*day),
	}
	drop := map[string]int64{
		"image gone": addScan(t, st, "deleted/app", "sha256:gone", "succeeded", 2*day),
	}
	// An older scan of the live image: replaced by the one above only if the
	// one above is newer in the table, so add the pair in order.
	drop["replaced scan"] = addScan(t, st, "team/app", "sha256:pair", "succeeded", 60*day)
	images.stored["team/pair"] = "sha256:pair"
	keep["its replacement"] = addScan(t, st, "team/app", "sha256:pair", "succeeded", 50*day)
	drop["old failure"] = addScan(t, st, "team/app", "sha256:live", "failed", 60*day)

	if _, err := Cleanup(st, fakeImages{err: errors.New("storage down")}, 30*day, time.Now()); err == nil {
		t.Fatal("a storage error must stop the cleanup")
	}
	n, err := Cleanup(st, images, 30*day, time.Now())
	if err != nil || n != int64(len(drop)) {
		t.Errorf("Cleanup = %d, %v, want %d", n, err, len(drop))
	}
	for what, id := range keep {
		if _, err := st.ScanByID(id); err != nil {
			t.Errorf("deleted: %s", what)
		}
	}
	for what, id := range drop {
		if _, err := st.ScanByID(id); !errors.Is(err, store.ErrScanNotFound) {
			t.Errorf("kept: %s", what)
		}
	}
	var orphans int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM scan_vulnerabilities WHERE scan_id NOT IN (SELECT id FROM scans)`).Scan(&orphans); err != nil || orphans != 0 {
		t.Errorf("%d vulnerability rows without a scan, %v", orphans, err)
	}
}

func TestInterruptedScansAreClosed(t *testing.T) {
	st := openTestStore(t)
	id := addScan(t, st, "team/app", "sha256:x", "running", time.Hour)
	closeInterrupted(st)
	if sc, err := st.ScanByID(id); err != nil || sc.Status != "failed" {
		t.Errorf("scan = %+v, %v", sc, err)
	}
}

func TestTrimLayerCache(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"fanal/fanal.db", "db/trivy.db"} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o700),
			os.WriteFile(filepath.Join(dir, f), make([]byte, 1000), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	d := &Dispatcher{cfg: Config{TrivyCacheDir: dir}}
	if n, err := d.trimLayerCache(2000); n != 0 || err != nil {
		t.Errorf("under the limit: %d, %v", n, err)
	}
	if n, err := d.trimLayerCache(500); n != 1000 || err != nil {
		t.Errorf("over the limit: %d, %v", n, err)
	}
	if fileExists(filepath.Join(dir, "fanal")) || !fileExists(filepath.Join(dir, "db/trivy.db")) {
		t.Error("the layer cache, and only it, must go")
	}
}
