package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dockyard/internal/cli"
)

func zipOf(t *testing.T, files ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for i := 0; i < len(files); i += 2 {
		w, err := zw.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(files[i+1]))
	}
	_ = zw.Close()
	return out.Bytes()
}

func TestComposerLibrary(t *testing.T) {
	eachBackend(t, func(t *testing.T, l *libServer) {
		const doc, file = "/composer/p2/my-team/lib.json", "/composer/files/my-team/lib/"
		lib := zipOf(t, "composer.json", `{"name":"My-Team/lib","require":{"php":">=8.1","monolog/monolog":"^2.0"},"scripts":{"post-install-cmd":"x"},"dist":{"url":"https://evil"}}`)
		l.want(404, "GET", doc, l.root, nil)
		l.want(201, "PUT", file+"1.0.0.zip", l.root, lib)
		l.want(201, "PUT", file+"1.0.0.zip", l.root, lib)
		l.want(409, "PUT", file+"1.0.0.zip", l.root, zipOf(t, "composer.json", `{"name":"my-team/lib"}`))
		l.want(201, "PUT", file+"1.1.0-rc.1.zip", l.root, zipOf(t, "lib-1.1/composer.json", `{"name":"my-team/lib","version":"v1.1.0-rc.1"}`, "lib-1.1/docs/composer.json", `{}`))
		l.want(201, "PUT", file+"0.9.0.zip", l.root, lib)

		for version, content := range map[string][]byte{
			"v2.0.0": lib, "2.0": lib, "2.0.0-RC1": lib, "2.0.0+b": lib,
			"2.0.0": zipOf(t, "composer.json", `{"name":"my-team/other"}`),
			"2.0.1": zipOf(t, "composer.json", `{"name":"my-team/lib","version":"1.0.0"}`),
			"2.0.2": zipOf(t, "src/deep/composer.json", `{"name":"my-team/lib"}`),
			"2.0.3": zipOf(t, "composer.json", `[]`),
			"2.0.4": zipOf(t, "composer.json", `null`),
			"2.0.5": []byte("not a zip"),
		} {
			l.want(400, "PUT", file+version+".zip", l.root, content)
		}
		l.want(413, "PUT", file+"2.0.0.zip", l.root, make([]byte, 1<<20+1))

		root := l.want(200, "GET", "/composer/packages.json", l.root, nil)
		if !strings.Contains(root, `"metadata-url":"`+publicURL+`/composer/p2/%package%.json"`) {
			t.Errorf("root = %s", root)
		}
		check := func() {
			t.Helper()
			var out struct {
				Packages map[string][]map[string]any `json:"packages"`
			}
			if err := json.Unmarshal([]byte(l.want(200, "GET", doc, l.root, nil)), &out); err != nil {
				t.Fatal(err)
			}
			v := out.Packages["my-team/lib"]
			if len(v) != 3 || v[0]["version"] != "1.1.0-rc.1" || v[1]["version"] != "1.0.0" || v[2]["version"] != "0.9.0" {
				t.Fatalf("versions = %v", v)
			}
			if v[1]["name"] != "my-team/lib" || v[1]["scripts"] != nil || v[1]["require"] == nil ||
				v[1]["dist"].(map[string]any)["url"] != publicURL+file+"1.0.0.zip" {
				t.Errorf("version = %v", v[1])
			}
		}
		check()
		if got := l.want(200, "GET", "/composer/p2/my-team/lib~dev.json", l.root, nil); !strings.Contains(got, `"my-team/lib":[]`) {
			t.Errorf("dev = %s", got)
		}
		if got := l.want(200, "GET", file+"1.0.0.zip", l.root, nil); got != string(lib) {
			t.Error("the archive changed")
		}
		l.gc()
		if _, err := l.svc.Reindex(); err != nil {
			t.Fatal(err)
		}
		check()
		if _, body := apiCall(t, l.url, "GET", "/api/admin/packages", l.jwt, nil); !strings.Contains(string(body), `"repo":"pkg/composer/my-team/lib","latest":"1.0.0"`) {
			t.Errorf("packages = %s", body)
		}
	})
}

func TestGoLibrary(t *testing.T) {
	eachBackend(t, func(t *testing.T, l *libServer) {
		const name, base = "example.com/Team/lib", "/go/example.com/!team/lib"
		module := func(version string) []byte {
			return zipOf(t, name+"@"+version+"/go.mod", "module "+name+" // comment\n\nrequire golang.org/x/text v0.3.0\n", name+"@"+version+"/a.go", "package a")
		}
		l.want(404, "GET", base+"/@v/list", l.root, nil)
		for _, v := range []string{"v1.0.0", "v1.10.0", "v1.9.0", "v1.11.0-rc.1"} {
			l.want(201, "PUT", base+"/@v/"+v+".zip", l.root, module(v))
		}
		l.want(201, "PUT", base+"/@v/v1.0.0.zip", l.root, module("v1.0.0"))
		l.want(409, "PUT", base+"/@v/v1.0.0.zip", l.root, zipOf(t, name+"@v1.0.0/a.go", "package b"))
		l.want(201, "PUT", base+"/v2/@v/v2.0.0.zip", l.root, zipOf(t, name+"/v2@v2.0.0/a.go", "package a")) // no go.mod

		for path, content := range map[string][]byte{
			base + "/@v/1.2.0.zip":                    module("1.2.0"),
			base + "/@v/v1.2.zip":                     module("v1.2"),
			base + "/@v/v2.0.0.zip":                   module("v2.0.0"), // the path must end with /v2
			base + "/@v/v1.2.0.zip":                   module("v1.3.0"),
			base + "/@v/v1.2.1.zip":                   zipOf(t, name+"@v1.2.1/go.mod", "module example.com/other\n"),
			base + "/@v/v1.2.3.zip":                   zipOf(t),
			"/go/example.com/team/lib/@v/v1.2.0.zip":  zipOf(t, "example.com/team/lib@v1.2.0/a.go", "x"), // other capitals
			"/go/example.com/Team/lib/@v/v1.2.0.zip":  module("v1.2.0"),
			"/go/nodomain/lib/@v/v1.2.0.zip":          zipOf(t, "nodomain/lib@v1.2.0/a.go", "x"),
			"/go/example.com/tags/@v/v1.2.0.zip":      zipOf(t, "example.com/tags@v1.2.0/a.go", "x"),
			"/go/example.com/../../x/@v/v1.2.0.zip":   module("v1.2.0"),
			"/go/example.com/!team/lib/@v/v1.2.0.exe": module("v1.2.0"),
		} {
			l.want(400, "PUT", path, l.root, content)
		}

		check := func() {
			t.Helper()
			if got := l.want(200, "GET", base+"/@v/list", l.root, nil); len(strings.Fields(got)) != 4 {
				t.Errorf("list = %q", got)
			}
			if got := l.want(200, "GET", base+"/@latest", l.root, nil); !strings.Contains(got, `"Version":"v1.10.0"`) || !strings.Contains(got, `"Time":"20`) {
				t.Errorf("latest = %s", got)
			}
			if got := l.want(200, "GET", base+"/@v/v1.0.0.mod", l.root, nil); !strings.Contains(got, "golang.org/x/text") {
				t.Errorf("mod = %s", got)
			}
			if got := l.want(200, "GET", base+"/v2/@v/v2.0.0.mod", l.root, nil); got != "module "+name+"/v2\n" {
				t.Errorf("synthesized mod = %q", got)
			}
			l.want(404, "GET", "/go/example.com/team/lib/@v/list", l.root, nil)
			l.want(404, "GET", "/go/example.com/team/lib/@v/v1.0.0.zip", l.root, nil)
			l.want(404, "GET", base+"/@v/v9.0.0.info", l.root, nil)
		}
		check()
		if got := l.want(200, "GET", base+"/@v/v1.0.0.zip", l.root, nil); got != string(module("v1.0.0")) {
			t.Error("the archive changed")
		}
		l.gc()
		if _, err := l.svc.Reindex(); err != nil {
			t.Fatal(err)
		}
		check() // capitals included, which the repository's name has lost
	})
}

func TestPhpAndGoAccessRights(t *testing.T) {
	l := newLibServer(t, nil)
	php := zipOf(t, "composer.json", `{"name":"secret/lib"}`)
	mod := zipOf(t, "example.com/secret@v1.0.0/a.go", "package a")
	team := l.robot("team", "pusher", "pkg/composer/team/*", "pkg/go/example.com/team/*")
	l.want(403, "PUT", "/composer/files/secret/lib/1.0.0.zip", team, php)
	l.want(403, "PUT", "/go/example.com/secret/@v/v1.0.0.zip", team, mod)
	// Absent reads as absent; present but closed must not send the build to
	// a public registry.
	l.want(404, "GET", "/composer/p2/secret/lib.json", team, nil)
	l.want(404, "GET", "/go/example.com/secret/@v/list", team, nil)
	l.want(201, "PUT", "/composer/files/secret/lib/1.0.0.zip", l.root, php)
	l.want(201, "PUT", "/go/example.com/secret/@v/v1.0.0.zip", l.root, mod)
	l.want(403, "GET", "/composer/p2/secret/lib.json", team, nil)
	l.want(403, "GET", "/composer/files/secret/lib/1.0.0.zip", team, nil)
	l.want(403, "GET", "/go/example.com/secret/@v/list", team, nil)
	l.want(401, "GET", "/go/example.com/secret/@v/list", creds{}, nil)
}

// The CLI publishes what is committed, and nothing else.
func TestCLIPublishesDirectories(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	l := newLibServer(t, nil)
	commit := func(files map[string]string) string {
		dir := t.TempDir()
		for name, content := range files {
			_ = os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755)
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}, {"tag", "v1.0.0"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0o600)
		return dir
	}
	p := &cli.Publisher{Server: l.url, Username: l.root.user, Password: l.root.pass}
	php := commit(map[string]string{"composer.json": `{"name":"my-team/lib"}`, "src/A.php": "<?php"})
	golang := commit(map[string]string{"go.mod": "module example.com/Lib\n", "a.go": "package a", "sub/go.mod": "module example.com/Lib/sub", "sub/b.go": "package b", "vendor/x/y/y.go": "package y"})
	for _, dir := range []string{php, golang} {
		if err := p.Publish([]string{dir}, ""); err != nil {
			t.Fatal(err)
		}
	}
	names := func(path string) string {
		raw := l.want(200, "GET", path, l.root, nil)
		zr, err := zip.NewReader(strings.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range zr.File {
			if !f.FileInfo().IsDir() {
				out = append(out, f.Name)
			}
		}
		return strings.Join(out, " ")
	}
	if got := names("/composer/files/my-team/lib/1.0.0.zip"); got != "composer.json src/A.php" {
		t.Errorf("php = %s", got)
	}
	if got := names("/go/example.com/!lib/@v/v1.0.0.zip"); got != "example.com/Lib@v1.0.0/a.go example.com/Lib@v1.0.0/go.mod" {
		t.Errorf("go = %s", got)
	}
	if err := p.Publish([]string{t.TempDir()}, ""); err == nil {
		t.Error("an empty directory was published")
	}
}
