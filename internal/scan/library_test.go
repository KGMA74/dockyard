package scan

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLowestVersion(t *testing.T) {
	for spec, want := range map[string]string{
		"4.17.21": "4.17.21", "^4.17.0": "4.17.0", "~1.2": "1.2.0", ">=2 <3": "2.0.0", "v1.0.0": "1.0.0",
		"1.x": "1.0.0", "1.2.*": "1.2.0", "^3 || ^4": "3.0.0", "1.0.0 - 2.0.0": "1.0.0", "^1.0.0-rc.1": "1.0.0-rc.1",
		"npm:@a/b@^2.1.0": "2.1.0", "*": "", "latest": "", "<2": "", "": "", "git+https://x/y.git#v1": "",
	} {
		if got := lowestVersion(spec); got != want {
			t.Errorf("lowestVersion(%q) = %q, want %q", spec, got, want)
		}
	}
}

func TestNpmLock(t *testing.T) {
	raw, err := npmLock([]byte(`{"name":"@me/x","version":"1.0.0","dependencies":{"lodash":"^4.17.0","any":"*"},
		"peerDependencies":{"react":">=18","lodash":"^3.0.0"},"devDependencies":{"jest":"^29.0.0"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		LockfileVersion int
		Packages        map[string]struct{ Version string }
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		t.Fatal(err)
	}
	if lock.LockfileVersion != 3 || len(lock.Packages) != 3 ||
		lock.Packages["node_modules/lodash"].Version != "4.17.0" || lock.Packages["node_modules/react"].Version != "18.0.0" {
		t.Errorf("lock = %s", raw)
	}
}

func TestDispatcherScansALibraryFromItsManifest(t *testing.T) {
	st := openTestStore(t)
	t.Setenv("HELPER_MODE", "report")
	t.Setenv("HELPER_REPORT", `{"Results":[{"Vulnerabilities":[{"VulnerabilityID":"CVE-2021-44228","Severity":"CRITICAL"}]}]}`)
	asked := make(chan string, 2)
	d := newTestDispatcher(t, st, func(c *Config) {
		c.TrivyCacheDir = t.TempDir()
		c.RegistryToken = func(string, time.Duration) (string, error) { return "", errors.New("a library is not pulled") }
		c.LibraryManifest = func(repo, version string) ([]byte, error) {
			asked <- repo + "@" + version
			return []byte("<project/>"), nil
		}
	})
	res, err := d.Enqueue("pkg/maven/bf/kgmadev/auth", "1.0.0", "sha256:aaa", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitForStatus(t, st, res.Scan.ID, "succeeded"); got.CriticalCount != 1 {
		t.Errorf("counts = %+v", got)
	}
	if got := <-asked; got != "pkg/maven/bf/kgmadev/auth@1.0.0" {
		t.Errorf("manifest asked for %q", got)
	}
}

func TestLibraryScanFallsBackToDirectDependencies(t *testing.T) {
	st := openTestStore(t)
	t.Setenv("HELPER_MODE", "maven-central-down")
	t.Setenv("HELPER_REPORT", `{"Results":[{"Vulnerabilities":[{"VulnerabilityID":"CVE-2021-44228","Severity":"CRITICAL"}]}]}`)
	d := newTestDispatcher(t, st, func(c *Config) {
		c.TrivyCacheDir = t.TempDir()
		c.LibraryManifest = func(string, string) ([]byte, error) { return []byte("<project/>"), nil }
	})
	d.mu.Lock()
	d.cfg.Offline = false // after the start: no database download
	d.cfg.Timeout = 20 * time.Second
	d.mu.Unlock()
	res, err := d.Enqueue("pkg/maven/bf/kgmadev/auth", "1.0.0", "sha256:bbb", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitForStatus(t, st, res.Scan.ID, "succeeded"); got.CriticalCount != 1 || got.Error != directOnly {
		t.Errorf("scan = %+v", got)
	}
}

func TestCacheDirIsAbsolute(t *testing.T) {
	t.Chdir(t.TempDir())
	d := newTestDispatcher(t, openTestStore(t), func(c *Config) { c.TrivyCacheDir = "data/trivy" })
	if !filepath.IsAbs(d.cfg.TrivyCacheDir) {
		t.Errorf("cache dir = %q", d.cfg.TrivyCacheDir)
	}
}

func TestLibraryArgs(t *testing.T) {
	online := buildLibraryArgs("", "/c", "/d", false, 0)
	if !slices.Contains(online, "--skip-db-update") || slices.Contains(online, "--offline-scan") || online[len(online)-1] != "/d" {
		t.Errorf("args = %v", online)
	}
	if offline := buildLibraryArgs("http://trivy", "/c", "/d", true, 0); !slices.Contains(offline, "--offline-scan") || slices.Contains(offline, "--skip-db-update") {
		t.Errorf("args = %v", offline)
	}
}
