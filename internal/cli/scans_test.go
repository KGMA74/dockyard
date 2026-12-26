package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeScans answers like the admin API: a scan queued, then running, then
// succeeded, and a report to download.
func fakeScans(t *testing.T, requested *map[string]string) *httptest.Server {
	t.Helper()
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/scans":
			_ = json.NewDecoder(r.Body).Decode(requested)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"scan":{"id":7,"status":"queued"},"cached":false}`))
		case r.URL.Path == "/api/admin/scans/7":
			status := "running"
			if polls.Add(1) >= 2 {
				status = "succeeded"
			}
			_ = json.NewEncoder(w).Encode(Scan{ID: 7, Name: "pkg/maven/com/example/auth", Reference: "1.0.0",
				Status: status, HighCount: 1, LowCount: 3})
		case r.URL.Path == "/api/admin/scans/7/report":
			if r.URL.Query().Get("format") != "csv" || r.URL.Query().Get("lang") != "fr" {
				t.Errorf("report query = %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Disposition", `attachment; filename="dockyard-scan-auth-1.0.0.csv"`)
			_, _ = w.Write([]byte("cve,severity\nCVE-1,HIGH\n"))
		case r.URL.Path == "/api/admin/scans":
			if r.URL.Query().Get("name") != "pkg/npm/scoped/team/auth" {
				t.Errorf("list query = %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"scans":[{"id":3,"name":"pkg/npm/scoped/team/auth","reference":"2.0.0","status":"succeeded","critical_count":1}],"count":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func loggedIn(t *testing.T, server string) {
	t.Helper()
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if err := (&Config{Server: server, Token: "tok", RefreshToken: "ref"}).Save(); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := Root("test")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestScansRunWaitsForALibraryScan(t *testing.T) {
	var requested map[string]string
	srv := fakeScans(t, &requested)
	loggedIn(t, srv.URL)

	out, err := run(t, "scans", "run", "com.example:auth", "1.0.0", "--wait", "--interval", "1ms")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if requested["name"] != "pkg/maven/com/example/auth" || requested["reference"] != "1.0.0" {
		t.Errorf("requested %v: the library is scanned in its repository, by version", requested)
	}
	if !strings.Contains(out, "succeeded") || !strings.Contains(out, "1 high") {
		t.Errorf("output = %s", out)
	}

	// The same findings stop a pipeline once they reach the threshold.
	if out, err := run(t, "scans", "run", "com.example:auth", "1.0.0", "--wait", "--interval", "1ms", "--fail-on", "high"); err == nil {
		t.Errorf("--fail-on high passed with a high finding: %s", out)
	}
	if _, err := run(t, "scans", "run", "team/app", "1.0", "--fail-on", "high"); err == nil {
		t.Error("--fail-on without --wait was accepted")
	}
}

func TestScansReportDownloads(t *testing.T) {
	srv := fakeScans(t, new(map[string]string))
	loggedIn(t, srv.URL)
	dir := t.TempDir()
	wd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	if out, err := run(t, "scans", "report", "7", "--format", "csv", "--lang", "fr"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "dockyard-scan-auth-1.0.0.csv"))
	if err != nil || !strings.Contains(string(raw), "CVE-1") {
		t.Errorf("report file = %q, %v", raw, err)
	}

	out, err := run(t, "scans", "report", "7", "-f", "csv", "--lang", "fr", "-o", "-")
	if err != nil || !strings.HasPrefix(out, "cve,severity") {
		t.Errorf("-o - = %q, %v", out, err)
	}
	if _, err := run(t, "scans", "report", "7", "--format", "html"); err == nil {
		t.Error("an unknown format was accepted")
	}
}

func TestScansListByLibrary(t *testing.T) {
	srv := fakeScans(t, new(map[string]string))
	loggedIn(t, srv.URL)
	// The fake server checks that @team/auth became its repository.
	if out, err := run(t, "scans", "list", "@team/auth"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
