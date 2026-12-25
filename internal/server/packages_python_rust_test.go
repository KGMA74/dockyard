package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

// upload sends what `twine upload` does.
func (l *libServer) upload(want int, c creds, name, version, filename string, content []byte, extra ...string) string {
	l.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := append([]string{":action", "file_upload", "name", name, "version", version,
		"sha256_digest", fmt.Sprintf("%x", sha256.Sum256(content)), "description", "a <b>README</b>"}, extra...)
	for i := 0; i < len(fields); i += 2 {
		_ = form.WriteField(fields[i], fields[i+1])
	}
	part, _ := form.CreateFormFile("content", filename)
	_, _ = part.Write(content)
	_ = form.Close()
	req, _ := http.NewRequest("POST", l.url+"/pypi/", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.SetBasicAuth(c.user, c.pass)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out bytes.Buffer
	_, _ = out.ReadFrom(resp.Body)
	if resp.StatusCode != want {
		l.t.Fatalf("upload %s = %d, want %d: %s", filename, resp.StatusCode, want, out.String())
	}
	return out.String()
}

func (l *libServer) simple(c creds, project string) (files []map[string]any, versions []any) {
	l.t.Helper()
	req, _ := http.NewRequest("GET", l.url+"/pypi/simple/"+project+"/", nil)
	req.Header.Set("Accept", "application/vnd.pypi.simple.v1+json, text/html; q=0.01")
	req.SetBasicAuth(c.user, c.pass)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var doc struct {
		Files    []map[string]any `json:"files"`
		Versions []any            `json:"versions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil || resp.StatusCode != 200 {
		l.t.Fatalf("simple %s = %d %v", project, resp.StatusCode, err)
	}
	return doc.Files, doc.Versions
}

func TestPypiLibrary(t *testing.T) {
	eachBackend(t, func(t *testing.T, l *libServer) {
		wheel, sdist := []byte("wheel"), []byte("sdist")
		const whl, tgz = "my_lib-1.0.0-py3-none-any.whl", "my_lib-1.0.0.tar.gz"
		l.want(404, "GET", "/pypi/simple/my-lib/", l.root, nil)
		l.upload(200, l.root, "My_Lib", "1.0.0", whl, wheel, "requires_python", ">=3.9", "requires_dist", "requests>=2.0")
		l.upload(200, l.root, "My_Lib", "1.0.0", tgz, sdist)
		l.upload(200, l.root, "my.lib", "1.0.0", whl, wheel) // same file again
		l.upload(409, l.root, "my-lib", "1.0.0", whl, []byte("rebuilt"))
		l.upload(200, l.root, "my-lib", "1.1.0rc1", "my_lib-1.1.0rc1-py3-none-any.whl", wheel)
		l.upload(200, l.root, "my-lib", "0.10.0", "my_lib-0.10.0.tar.gz", sdist)

		for _, bad := range [][3]string{
			{"my-lib", "1.0.0-rc1", "my_lib-1.0.0-rc1.tar.gz"},
			{"my-lib", "1.0.0+local", "my_lib-1.0.0+local.tar.gz"},
			{"my-lib", "2.0.0", whl},
			{"other", "1.0.0", whl},
			{"my-lib", "2.0.0", "my_lib-2.0.0.exe"},
			{"my-lib", "2.0.0", "../my_lib-2.0.0.tar.gz.sh"},
			{"../npm/plain/x", "1.0.0", "x-1.0.0.tar.gz"},
			{"", "1.0.0", "x-1.0.0.tar.gz"},
		} {
			l.upload(400, l.root, bad[0], bad[1], bad[2], sdist)
		}
		l.upload(400, l.root, "my-lib", "3.0.0", "my_lib-3.0.0.tar.gz", sdist, "sha256_digest", strings.Repeat("0", 64))
		l.upload(413, l.root, "my-lib", "3.0.0", "my_lib-3.0.0.tar.gz", make([]byte, 1<<20+1))

		check := func() {
			t.Helper()
			files, versions := l.simple(l.root, "My.Lib") // any spelling
			if len(files) != 4 || len(versions) != 3 {
				t.Fatalf("%d files, versions %v", len(files), versions)
			}
			f := files[0]
			if f["filename"] != whl || f["requires-python"] != ">=3.9" ||
				f["url"] != publicURL+"/pypi/files/my-lib/1.0.0/"+whl ||
				f["hashes"].(map[string]any)["sha256"] != fmt.Sprintf("%x", sha256.Sum256(wheel)) {
				t.Errorf("file = %v", f)
			}
			if doc, err := l.svc.DependencyDocument("pkg/pypi/my-lib", "1.0.0"); err != nil || !strings.Contains(string(doc), "requests") {
				t.Errorf("dependencies = %s, %v", doc, err)
			}
		}
		check()
		page := l.want(200, "GET", "/pypi/simple/my-lib", l.root, nil)
		if !strings.Contains(page, `data-requires-python="&gt;=3.9"`) || !strings.Contains(page, whl+"#sha256=") {
			t.Errorf("page = %s", page)
		}
		if got := l.want(200, "GET", "/pypi/files/my-lib/1.0.0/"+whl, l.root, nil); got != string(wheel) {
			t.Errorf("wheel = %q", got)
		}
		l.gc()
		if _, err := l.svc.Reindex(); err != nil {
			t.Fatal(err)
		}
		check()

		status, body := apiCall(t, l.url, "GET", "/api/admin/packages", l.jwt, nil)
		if status != 200 || !strings.Contains(string(body), `"repo":"pkg/pypi/my-lib","latest":"1.0.0","versions":3`) {
			t.Errorf("packages = %d %s", status, body)
		}
	})
}

// A restricted account asks for every dependency it needs, private or not.
func TestPypiHidesOnlyWhatIsAbsent(t *testing.T) {
	l := newLibServer(t, nil)
	l.upload(200, l.root, "secret-lib", "1.0.0", "secret_lib-1.0.0.tar.gz", []byte("x"))
	team := l.robot("team", "pusher", "pkg/pypi/team-*")
	reader := l.robot("reader", "reader")
	l.want(404, "GET", "/pypi/simple/requests/", team, nil)
	l.want(403, "GET", "/pypi/simple/secret-lib/", team, nil)
	l.want(403, "GET", "/pypi/files/secret-lib/1.0.0/secret_lib-1.0.0.tar.gz", team, nil)
	// The name is in the form: the path alone says nothing about rights.
	l.upload(403, team, "secret-lib", "1.0.1", "secret_lib-1.0.1.tar.gz", []byte("x"))
	l.upload(403, reader, "team-lib", "1.0.0", "team_lib-1.0.0.tar.gz", []byte("x"))
	l.upload(200, team, "team-lib", "1.0.0", "team_lib-1.0.0.tar.gz", []byte("x"))
	l.upload(401, creds{team.user, "wrong"}, "team-lib", "1.0.0", "team_lib-1.0.0.tar.gz", []byte("x"))
}

func crateBody(name, version string, crate []byte) []byte {
	meta := fmt.Appendf(nil, `{"name":%q,"vers":%q,"deps":[
		{"name":"serde","version_req":"^1.0.100","features":["derive"],"optional":true,"default_features":true,"target":null,"kind":"normal","registry":"https://github.com/rust-lang/crates.io-index"},
		{"name":"rand","version_req":"^0.8","features":[],"optional":false,"default_features":true,"target":null,"kind":"normal","registry":null,"explicit_name_in_toml":"dice"}],
		"features":{"default":["std"],"std":[],"json":["dep:serde"]},"links":null,"rust_version":"1.70","description":"x"}`, name, version)
	var body bytes.Buffer
	_ = binary.Write(&body, binary.LittleEndian, uint32(len(meta)))
	body.Write(meta)
	_ = binary.Write(&body, binary.LittleEndian, uint32(len(crate)))
	body.Write(crate)
	return body.Bytes()
}

func TestCargoLibrary(t *testing.T) {
	eachBackend(t, func(t *testing.T, l *libServer) {
		const publish, index = "/cargo/api/v1/crates/new", "/cargo/index/my/-l/my-lib"
		crate := []byte("crate bytes")
		l.want(404, "GET", index, l.root, nil)
		l.want(200, "PUT", publish, l.root, crateBody("my-lib", "1.0.0", crate))
		l.want(200, "PUT", publish, l.root, crateBody("my-lib", "1.0.0", crate))
		if body := l.want(409, "PUT", publish, l.root, crateBody("my-lib", "1.0.0", []byte("other"))); !strings.Contains(body, `"errors":[{"detail"`) {
			t.Errorf("cargo cannot read this error: %s", body)
		}
		l.want(200, "PUT", publish, l.root, crateBody("my-lib", "1.1.0", []byte("crate 2")))
		for _, bad := range [][]byte{
			crateBody("my-lib", "1.0", crate), crateBody("my-lib", "1.0.0+b", crate), crateBody("MyLib", "1.0.0", crate),
			crateBody("../x", "1.0.0", crate), crateBody("tags", "1.0.0", crate),
			crateBody("my-lib", "2.0.0", crate)[:300], []byte("x"), {255, 255, 255, 255},
		} {
			l.want(400, "PUT", publish, l.root, bad)
		}
		whole := crateBody("my-lib", "2.0.0", crate)
		l.want(400, "PUT", publish, l.root, whole[:len(whole)-3])
		l.want(413, "PUT", publish, l.root, crateBody("my-lib", "2.0.0", make([]byte, 1<<20+1)))

		cfg := l.want(200, "GET", "/cargo/index/config.json", l.root, nil)
		if !strings.Contains(cfg, `"dl":"`+publicURL+`/cargo/api/v1/crates"`) || !strings.Contains(cfg, `"auth-required":true`) {
			t.Errorf("config = %s", cfg)
		}
		l.want(401, "GET", "/cargo/index/config.json", creds{}, nil)
		read := func() (out []map[string]any) {
			t.Helper()
			for line := range strings.Lines(l.want(200, "GET", index, l.root, nil)) {
				var e map[string]any
				if err := json.Unmarshal([]byte(line), &e); err != nil {
					t.Fatal(err)
				}
				out = append(out, e)
			}
			return out
		}
		check := func(yanked bool) {
			t.Helper()
			e := read()
			if len(e) != 2 || e[0]["yanked"] != yanked || e[1]["yanked"] != false {
				t.Fatalf("index = %v", e)
			}
			dice := e[0]["deps"].([]any)[1].(map[string]any)
			if e[0]["cksum"] != fmt.Sprintf("%x", sha256.Sum256(crate)) || dice["name"] != "dice" || dice["package"] != "rand" || dice["req"] != "^0.8" ||
				e[0]["v"] != 2.0 || e[0]["features2"].(map[string]any)["json"] == nil || e[0]["features"].(map[string]any)["std"] == nil {
				t.Errorf("entry = %v", e[0])
			}
		}
		check(false)
		if got := l.want(200, "GET", "/cargo/api/v1/crates/my-lib/1.0.0/download", l.root, nil); got != string(crate) {
			t.Errorf("crate = %q", got)
		}

		l.want(200, "DELETE", "/cargo/api/v1/crates/my-lib/1.0.0/yank", l.root, nil)
		l.want(404, "DELETE", "/cargo/api/v1/crates/my-lib/9.0.0/yank", l.root, nil)
		check(true)
		l.gc()
		if _, err := l.svc.Reindex(); err != nil {
			t.Fatal(err)
		}
		check(true)
		if _, body := apiCall(t, l.url, "GET", "/api/admin/packages/versions?name=pkg/cargo/my-lib", l.jwt, nil); !strings.Contains(string(body), `"tags":["yanked"]`) {
			t.Errorf("versions = %s", body)
		}
		// A withdrawn version is not the one to install.
		l.want(200, "DELETE", "/cargo/api/v1/crates/my-lib/1.1.0/yank", l.root, nil)
		l.want(200, "PUT", "/cargo/api/v1/crates/my-lib/1.0.0/unyank", l.root, nil)
		if got := l.want(200, "GET", "/cargo/api/v1/crates?q=LIB&per_page=5", l.root, nil); got != `{"crates":[{"name":"my-lib","max_version":"1.0.0","description":"x"}],"meta":{"total":1}}`+"\n" {
			t.Errorf("search = %s", got)
		}
		if _, body := apiCall(t, l.url, "GET", "/api/admin/packages", l.jwt, nil); !strings.Contains(string(body), `"latest":"1.0.0"`) {
			t.Errorf("packages = %s", body)
		}
		if strings.Contains(l.want(200, "GET", index, l.root, nil), "description") {
			t.Error("the index carries descriptions")
		}
		l.want(200, "PUT", "/cargo/api/v1/crates/my-lib/1.1.0/unyank", l.root, nil)
		l.want(200, "GET", "/cargo/api/v1/crates/my-lib/1.0.0/download", l.root, nil) // still there for lockfiles
		l.want(200, "PUT", "/cargo/api/v1/crates/my-lib/1.0.0/unyank", l.root, nil)
		check(false)

		// cargo sends its token as the whole Authorization header.
		req, _ := http.NewRequest("GET", l.url+index, nil)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(l.root.user+":"+l.root.pass)))
		if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
			t.Errorf("token = %v %v", resp, err)
		}
	})
}

func TestCargoAccessRights(t *testing.T) {
	l := newLibServer(t, nil)
	const publish = "/cargo/api/v1/crates/new"
	team := l.robot("team", "pusher", "pkg/cargo/team-*")
	reader := l.robot("reader", "reader", "pkg/*")
	l.want(200, "PUT", publish, l.root, crateBody("secret", "1.0.0", []byte("x")))
	l.want(200, "PUT", publish, team, crateBody("team-lib", "1.0.0", []byte("x")))
	l.want(403, "PUT", publish, team, crateBody("secret", "1.0.1", []byte("x")))
	l.want(403, "PUT", publish, reader, crateBody("team-lib", "1.0.1", []byte("x")))
	if got := l.want(200, "GET", "/cargo/api/v1/crates?q=", team, nil); strings.Contains(got, "secret") || !strings.Contains(got, "team-lib") {
		t.Errorf("search = %s", got)
	}
	l.want(403, "GET", "/cargo/index/se/cr/secret", team, nil)
	l.want(403, "DELETE", "/cargo/api/v1/crates/secret/1.0.0/yank", team, nil)
	l.want(403, "DELETE", "/cargo/api/v1/crates/team-lib/1.0.0/yank", reader, nil)
	l.want(404, "GET", "/cargo/index/te/am/secret", team, nil) // the prefix must be the crate's
}
