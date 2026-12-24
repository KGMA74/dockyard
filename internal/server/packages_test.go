package server

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"dockyard/internal/packages"
	"dockyard/internal/retention"
	"dockyard/internal/storage"
	"dockyard/internal/store"
)

const publicURL = "https://registry.example.com"

type libServer struct {
	t       *testing.T
	url     string
	jwt     string
	backend packages.Backend
	svc     *packages.Service
	store   *store.Store
	root    creds // may publish anything; a robot, as user passwords cost a bcrypt per request
}

// eachBackend runs a test on local storage and, when a server is configured
// (see TestS3BackendContract), on S3.
func eachBackend(t *testing.T, test func(t *testing.T, l *libServer)) {
	t.Run("local", func(t *testing.T) { test(t, newLibServer(t, nil)) })
	t.Run("s3", func(t *testing.T) {
		endpoint := os.Getenv("DOCKYARD_TEST_S3_ENDPOINT")
		if endpoint == "" {
			t.Skip("DOCKYARD_TEST_S3_ENDPOINT not set")
		}
		b, err := storage.NewS3(endpoint, os.Getenv("DOCKYARD_TEST_S3_ACCESS_KEY"), os.Getenv("DOCKYARD_TEST_S3_SECRET_KEY"),
			fmt.Sprintf("dockyard-lib-%d", time.Now().UnixNano()), "us-east-1", false)
		if err != nil {
			t.Fatal(err)
		}
		test(t, newLibServer(t, b))
	})
}

func newLibServer(t *testing.T, backend packages.Backend) *libServer {
	t.Helper()
	l := &libServer{t: t}
	h := newTestServer(t, func(s *Server) {
		s.v2AuthEnabled = true
		s.v2AnonymousPull = true // must not open libraries
		if backend != nil {
			s.backend = backend
			s.stats = newStatsCache(backend, time.Minute)
		}
		l.backend = s.backend.(packages.Backend)
		l.store = s.store
		svc, err := packages.New(l.backend, s.store, s.events, filepath.Join(t.TempDir(), "tmp"))
		if err != nil {
			t.Fatal(err)
		}
		l.svc, s.packages, s.packagesPublicURL, s.packagesMaxBytes = svc, svc, publicURL, 1<<20
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	l.url = srv.URL
	l.jwt = loginAs(t, srv.URL, "admin", "test-password")
	l.root = l.robot("root", "pusher")
	return l
}

type creds struct{ user, pass string }

func (l *libServer) do(method, path string, c creds, body []byte) (int, string, http.Header) {
	l.t.Helper()
	req, err := http.NewRequest(method, l.url+path, bytes.NewReader(body))
	if err != nil {
		l.t.Fatal(err)
	}
	if c.user != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), resp.Header
}

func (l *libServer) want(status int, method, path string, c creds, body []byte) string {
	l.t.Helper()
	got, resp, _ := l.do(method, path, c, body)
	if got != status {
		l.t.Fatalf("%s %s = %d, want %d: %s", method, path, got, status, resp)
	}
	return resp
}

func (l *libServer) robot(name, role string, patterns ...string) creds {
	r := createRobot(l.t, l.url, l.jwt, map[string]any{"name": name, "role": role, "repo_patterns": patterns})
	return creds{r.Username, r.Secret}
}

func (l *libServer) gc() {
	l.t.Helper()
	if _, err := storage.CollectGarbage(l.backend, storage.GCOptions{}); err != nil {
		l.t.Fatal(err)
	}
}

const libBase = "/maven/bf/kgmadev/thil-starter/"

func npmBody(name, version, distTag string, tarball []byte) []byte {
	s1, s512 := sha1.Sum(tarball), sha512.Sum512(tarball)
	raw, _ := json.Marshal(map[string]any{
		"_id": name, "name": name,
		"dist-tags": map[string]string{distTag: version},
		"versions": map[string]any{version: map[string]any{
			"name": name, "version": version, "dependencies": map[string]string{"left-pad": "^1.0.0"},
			"dist": map[string]any{
				"shasum":    fmt.Sprintf("%x", s1),
				"integrity": "sha512-" + base64.StdEncoding.EncodeToString(s512[:]),
				"tarball":   "http://evil.example.com/x.tgz",
			},
		}},
		"_attachments": map[string]any{name + "-" + version + ".tgz": map[string]any{
			"content_type": "application/octet-stream", "data": base64.StdEncoding.EncodeToString(tarball), "length": len(tarball),
		}},
	})
	return raw
}

func TestMavenLibrary(t *testing.T) {
	eachBackend(t, func(t *testing.T, l *libServer) {
		jar, pom := []byte("jar bytes"), []byte("<project/>")
		v1 := libBase + "1.0.0/thil-starter-1.0.0"

		// Maven and Gradle need this exact challenge to send credentials.
		status, _, h := l.do("GET", v1+".jar", creds{}, nil)
		if status != 401 || h.Get("WWW-Authenticate") != `Basic realm="Dockyard"` {
			t.Fatalf("anonymous = %d %q", status, h.Get("WWW-Authenticate"))
		}
		l.want(404, "GET", v1+".jar", l.root, nil)
		l.want(404, "GET", libBase+"maven-metadata.xml", l.root, nil)

		l.want(201, "PUT", v1+".jar", l.root, jar)
		l.want(201, "PUT", v1+".jar.sha1", l.root, fmt.Appendf(nil, "%x", sha1.Sum(jar)))
		l.want(400, "PUT", v1+".jar.sha1", l.root, []byte("0000"))
		l.want(201, "PUT", v1+".pom", l.root, pom)
		l.want(201, "PUT", libBase+"maven-metadata.xml", l.root, []byte("ignored"))
		l.want(201, "PUT", libBase+"maven-metadata.xml.sha1", l.root, []byte("ignored"))

		// Same content again passes; other content is refused.
		l.want(201, "PUT", v1+".jar", l.root, jar)
		l.want(409, "PUT", v1+".jar", l.root, []byte("rebuilt"))
		if got := l.want(200, "GET", v1+".jar", l.root, nil); got != string(jar) {
			t.Errorf("jar = %q", got)
		}
		if got := l.want(200, "GET", v1+".jar.sha512", l.root, nil); got != fmt.Sprintf("%x", sha512.Sum512(jar)) {
			t.Errorf("sha512 = %q", got)
		}

		l.want(400, "PUT", libBase+"1.0.1-SNAPSHOT/thil-starter-1.0.1-SNAPSHOT.jar", l.root, jar)
		l.want(400, "PUT", libBase+"1.0.0+b1/thil-starter-1.0.0+b1.jar", l.root, jar)
		l.want(413, "PUT", libBase+"9.0.0/thil-starter-9.0.0.jar", l.root, make([]byte, 1<<20+1))

		l.want(201, "PUT", libBase+"1.10.0/thil-starter-1.10.0.jar", l.root, jar)
		l.want(201, "PUT", libBase+"1.9.0/thil-starter-1.9.0.jar", l.root, jar)
		l.want(201, "PUT", libBase+"1.10.0-rc.1/thil-starter-1.10.0-rc.1.jar", l.root, jar)
		meta := l.want(200, "GET", libBase+"maven-metadata.xml", l.root, nil)
		if !strings.Contains(meta, "<release>1.10.0</release>") || !strings.Contains(meta, "<groupId>bf.kgmadev</groupId>") {
			t.Errorf("metadata:\n%s", meta)
		}
		if got := l.want(200, "GET", libBase+"maven-metadata.xml.sha1", l.root, nil); got != fmt.Sprintf("%x", sha1.Sum([]byte(meta))) {
			t.Error("metadata checksum does not match the metadata")
		}

		// A collection with no grace period keeps every file, and replaced
		// manifests do not pile up.
		l.gc()
		l.want(200, "GET", v1+".jar", l.root, nil)
		l.want(200, "GET", v1+".pom", l.root, nil)

		// The index is only an index.
		if err := l.store.ReplacePackages(nil, nil); err != nil {
			t.Fatal(err)
		}
		l.want(404, "GET", v1+".jar", l.root, nil)
		if status, body := apiCall(t, l.url, "POST", "/api/admin/packages/reindex", l.jwt, nil); status != 200 || !strings.Contains(string(body), `"versions":4`) {
			t.Fatalf("reindex = %d %s", status, body)
		}
		if got := l.want(200, "GET", libBase+"maven-metadata.xml", l.root, nil); got != meta {
			t.Errorf("metadata changed after reindex:\n%s", got)
		}
		l.want(200, "GET", v1+".pom.md5", l.root, nil)
	})
}

func TestNpmLibrary(t *testing.T) {
	eachBackend(t, func(t *testing.T, l *libServer) {
		const encoded, plain = "/npm/@kgmadev%2fauth", "/npm/@kgmadev/auth"
		tgz := []byte("tarball 1")
		l.want(404, "GET", encoded, l.root, nil)
		l.want(201, "PUT", encoded, l.root, npmBody("@kgmadev/auth", "1.0.0", "latest", tgz))
		l.want(201, "PUT", encoded, l.root, npmBody("@kgmadev/auth", "1.0.0", "latest", tgz))
		l.want(409, "PUT", encoded, l.root, npmBody("@kgmadev/auth", "1.0.0", "latest", []byte("other")))
		l.want(201, "PUT", encoded, l.root, npmBody("@kgmadev/auth", "2.0.0-beta.1", "beta", []byte("tarball 2")))
		l.want(400, "PUT", encoded, l.root, npmBody("@kgmadev/other", "1.0.0", "latest", tgz))
		l.want(400, "PUT", encoded, l.root, npmBody("@kgmadev/auth", "1.0.0+b", "latest", tgz))
		l.want(400, "PUT", encoded, l.root, npmBody("@kgmadev/auth", "3.0.0", "4.0.0", tgz))

		type document struct {
			DistTags map[string]string `json:"dist-tags"`
			Versions map[string]struct {
				Dependencies map[string]string `json:"dependencies"`
				Dist         struct{ Tarball, Integrity, Shasum string }
			} `json:"versions"`
		}
		read := func() (d document) {
			t.Helper()
			if err := json.Unmarshal([]byte(l.want(200, "GET", encoded, l.root, nil)), &d); err != nil {
				t.Fatal(err)
			}
			return d
		}
		check := func() {
			t.Helper()
			d := read()
			v := d.Versions["1.0.0"]
			if d.DistTags["latest"] != "1.0.0" || d.DistTags["beta"] != "2.0.0-beta.1" || len(d.Versions) != 2 {
				t.Errorf("document = %+v", d)
			}
			if v.Dist.Tarball != publicURL+plain+"/-/auth-1.0.0.tgz" || v.Dependencies["left-pad"] == "" ||
				v.Dist.Shasum != fmt.Sprintf("%x", sha1.Sum(tgz)) {
				t.Errorf("1.0.0 = %+v", v)
			}
		}
		check()
		if got := l.want(200, "GET", plain+"/-/auth-1.0.0.tgz", l.root, nil); got != string(tgz) {
			t.Errorf("tarball = %q", got)
		}
		l.gc()
		if _, err := l.svc.Reindex(); err != nil {
			t.Fatal(err)
		}
		check()

		tags := "/npm/-/package/@kgmadev%2fauth/dist-tags"
		l.want(200, "PUT", tags+"/next", l.root, []byte(`"2.0.0-beta.1"`))
		l.want(404, "PUT", tags+"/next", l.root, []byte(`"7.0.0"`))
		l.want(404, "PUT", tags+"/next", l.root, []byte(`"beta"`)) // a tag is not a version
		l.want(200, "DELETE", tags+"/beta", l.root, nil)
		if got := l.want(200, "GET", tags, l.root, nil); strings.TrimSpace(got) != `{"latest":"1.0.0","next":"2.0.0-beta.1"}` {
			t.Errorf("dist-tags = %s", got)
		}

		// Deleting the version "latest" points at leaves an installable package.
		del := "/api/admin/packages/versions?name=pkg/npm/scoped/kgmadev/auth&version="
		if status, _ := apiCall(t, l.url, "DELETE", del+"latest", l.jwt, nil); status != 404 {
			t.Errorf("delete by dist-tag = %d", status)
		}
		if status, body := apiCall(t, l.url, "DELETE", del+"1.0.0", l.jwt, nil); status != 204 {
			t.Fatalf("delete = %d %s", status, body)
		}
		if d := read(); d.DistTags["latest"] != "2.0.0-beta.1" || len(d.Versions) != 1 {
			t.Errorf("after delete: %+v", d)
		}
		l.want(200, "GET", "/npm/-/ping", l.root, nil)
		if got := l.want(200, "GET", "/npm/-/whoami", l.root, nil); !strings.Contains(got, `"robot+root"`) {
			t.Error(got)
		}
	})
}

// Gradle and Maven upload a version's files in parallel; each upload
// rewrites the version's manifest.
func TestConcurrentUploadsKeepEveryFile(t *testing.T) {
	eachBackend(t, func(t *testing.T, l *libServer) {
		const files = 12
		var wg sync.WaitGroup
		for i := range files {
			wg.Go(func() {
				path := fmt.Sprintf("%s1.0.0/thil-starter-1.0.0-part%d.jar", libBase, i)
				if status, body, _ := l.do("PUT", path, l.root, fmt.Appendf(nil, "part %d", i)); status != 201 {
					t.Errorf("part %d = %d %s", i, status, body)
				}
			})
		}
		wg.Wait()
		l.gc()
		if _, err := l.svc.Reindex(); err != nil { // read back from the manifest
			t.Fatal(err)
		}
		for i := range files {
			l.want(200, "GET", fmt.Sprintf("%s1.0.0/thil-starter-1.0.0-part%d.jar", libBase, i), l.root, nil)
		}
	})
}

func TestLibraryAccessRights(t *testing.T) {
	l := newLibServer(t, nil)
	jar := libBase + "1.0.0/thil-starter-1.0.0.jar"
	ci := l.robot("ci", "pusher", "pkg/maven/bf/kgmadev/*")
	npmOnly := l.robot("npm-only", "pusher", "pkg/npm/*")
	images := l.robot("images", "pusher", "team-a/*")
	reader := l.robot("reader", "reader", "pkg/*")

	l.want(201, "PUT", jar, ci, []byte("jar"))
	// Published at the group level for Maven plugins, and ignored.
	l.want(201, "PUT", "/maven/bf/kgmadev/maven-metadata.xml", ci, []byte("x"))
	l.want(403, "PUT", "/maven/bf/other/lib/1.0.0/lib-1.0.0.jar", ci, []byte("jar"))
	l.want(200, "GET", jar, reader, nil)
	l.want(403, "PUT", libBase+"1.0.0/thil-starter-1.0.0.pom", reader, []byte("x"))
	l.want(403, "PUT", libBase+"maven-metadata.xml", reader, []byte("x"))
	l.want(403, "GET", jar, images, nil)
	l.want(401, "GET", jar, creds{ci.user, "wrong"}, nil)

	for _, path := range []string{
		jar,
		libBase + "maven-metadata.xml",
		"/npm/x/../../maven/bf/kgmadev/thil-starter/1.0.0/thil-starter-1.0.0.jar",
		"/npm/x%2f..%2f..%2fmaven%2fbf%2fkgmadev%2fthil-starter/-/thil-starter-1.0.0.tgz",
		"/npm/@x%2f..%2f..%2f..%2fmaven%2fbf%2fkgmadev%2fthil-starter",
		"/maven/..%2fnpm/bf/kgmadev/thil-starter/1.0.0/thil-starter-1.0.0.jar",
		"/maven/bf%2fkgmadev%2fthil-starter/1.0.0/thil-starter-1.0.0.jar",
	} {
		if status, body, _ := l.do("GET", path, npmOnly, nil); status != 403 && status != 404 {
			t.Errorf("npm-only robot: GET %s = %d %q", path, status, body)
		}
	}

	// V2_ANONYMOUS_PULL is on in this server: /v2 must not be a way around.
	repo := "/v2/pkg/maven/bf/kgmadev/thil-starter"
	for _, c := range []creds{{}, l.root} {
		l.want(403, "GET", repo+"/manifests/1.0.0", c, nil)
		l.want(403, "GET", repo+"/tags/list", c, nil)
	}
	l.want(403, "PUT", repo+"/manifests/1.0.0", l.root, []byte(`{}`))
	l.want(403, "PUT", "/v2/pkg/x/manifests/1.0.0", l.root, []byte(`{}`))
	l.want(403, "POST", "/v2/pkg/x/blobs/uploads/", l.root, nil)

	// Only an admin deletes a version.
	if status := basicStatus(t, l.url, "DELETE", "/npm/a/-rev/1", ci.user, ci.pass); status != 403 && status != 400 {
		t.Errorf("npm unpublish = %d", status)
	}
}

func TestLibrariesStayOutOfImages(t *testing.T) {
	l := newLibServer(t, nil)
	jar := libBase + "1.0.0/thil-starter-1.0.0.jar"
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		l.want(201, "PUT", libBase+v+"/thil-starter-"+v+".jar", l.root, []byte("jar"+v))
	}
	token := fetchToken(t, l.url, l.root.user, l.root.pass)
	pushImage(t, l.url, token, "team-a/app", "1.0")

	for _, path := range []string{"/api/admin/repositories", "/api/admin/repositories/search", "/api/admin/insights"} {
		status, body := apiCall(t, l.url, "GET", path, l.jwt, nil)
		if status != 200 || strings.Contains(string(body), "pkg/") || !strings.Contains(string(body), "team-a/app") {
			t.Errorf("%s = %d %s", path, status, body)
		}
	}
	if body := l.want(200, "GET", "/v2/_catalog", l.root, nil); strings.Contains(body, "pkg/") {
		t.Errorf("_catalog = %s", body)
	}
	if st, err := l.backend.Stats(); err != nil || st.RepoCount != 1 {
		t.Errorf("RepoCount = %d", st.RepoCount)
	}

	if _, err := l.store.CreateRetentionPolicy(store.RetentionPolicy{RepoPattern: "*", KeepN: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	plan, err := retention.New(l.store, l.backend).Evaluate(time.Now().AddDate(1, 0, 0))
	if err != nil || slices.ContainsFunc(plan.Delete, func(c retention.Candidate) bool { return strings.HasPrefix(c.Repo, "pkg/") }) {
		t.Errorf("retention plan = %+v, %v", plan, err)
	}

	for _, q := range []string{"/api/admin/repositories?name=", "/api/admin/repositories/manifests?name="} {
		if status, _ := apiCall(t, l.url, "DELETE", q+"pkg/maven/bf/kgmadev/thil-starter", l.jwt, nil); status != 400 {
			t.Errorf("DELETE %s = %d, want 400", q, status)
		}
	}
	l.want(200, "GET", jar, l.root, nil)

	status, body := apiCall(t, l.url, "GET", "/api/admin/packages", l.jwt, nil)
	if status != 200 || !strings.Contains(string(body), `"latest":"1.2.0","versions":3`) {
		t.Errorf("packages = %d %s", status, body)
	}
}

func TestLibrariesDisabled(t *testing.T) {
	srv := httptest.NewServer(newTestServer(t, nil))
	t.Cleanup(srv.Close)
	if got := basicStatus(t, srv.URL, "GET", "/npm/x", "admin", "test-password"); got != 404 {
		t.Errorf("GET /npm/x = %d, want 404", got)
	}
	jwt := loginAs(t, srv.URL, "admin", "test-password")
	if status, body := apiCall(t, srv.URL, "GET", "/api/admin/packages", jwt, nil); status != 200 || !strings.Contains(string(body), `"enabled":false`) {
		t.Errorf("packages = %d %s", status, body)
	}
}
