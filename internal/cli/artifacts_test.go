package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Archive builders, shared with the publishing tests.

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func writeTemp(t *testing.T, name string, body []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const wheelMetadata = `Metadata-Version: 2.1
Name: team-lib
Version: 1.2.0
Summary: Team helpers
Requires-Python: >=3.10
Requires-Dist: requests>=2.31
Requires-Dist: pydantic<3; extra == "models"

A long description that is not read.
`

func TestReadPOM(t *testing.T) {
	pom := writeTemp(t, "auth-1.0.0.pom", []byte(`<project>
  <parent><groupId>bf.kgmadev</groupId><version>1.0.0</version></parent>
  <artifactId>auth</artifactId>
  <dependencies><dependency><groupId>x</groupId><artifactId>y</artifactId><version>9</version></dependency></dependencies>
</project>`))
	got, err := readPOM(pom)
	if err != nil {
		t.Fatal(err)
	}
	if got != (mavenCoordinates{"bf.kgmadev", "auth", "1.0.0"}) {
		t.Errorf("coordinates = %+v: a module inherits group and version from its parent", got)
	}
	if got.Dir() != "bf/kgmadev/auth/1.0.0" || got.Prefix() != "auth-1.0.0" {
		t.Errorf("dir %q, prefix %q", got.Dir(), got.Prefix())
	}

	for name, body := range map[string]string{
		"placeholder": `<project><groupId>a</groupId><artifactId>b</artifactId><version>${revision}</version></project>`,
		"no version":  `<project><groupId>a</groupId><artifactId>b</artifactId></project>`,
		"not xml":     `{"name": "x"}`,
	} {
		if _, err := readPOM(writeTemp(t, "pom.xml", []byte(body))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestReadNpmTarball(t *testing.T) {
	got, err := readNpmTarball(tarGz(t, map[string]string{
		"package/README.md":                 "x",
		"package/lib/package.json":          `{"name":"nested","version":"9.9.9"}`,
		"package/package.json":              `{"name":"@team/auth","version":"1.0.0","dependencies":{"jose":"^5.0.0"}}`,
		"package/node_modules/package.json": `{"name":"dep","version":"0.0.1"}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "@team/auth" || got.Version != "1.0.0" || got.Raw["dependencies"] == nil {
		t.Errorf("manifest = %+v: only the top package.json counts", got)
	}
	if _, err := readNpmTarball(tarGz(t, map[string]string{"package/index.js": "x"})); err == nil {
		t.Error("a tarball without package.json was accepted")
	}
	if _, err := readNpmTarball([]byte("not gzip")); err == nil {
		t.Error("garbage was accepted")
	}
}

func TestReadPypiDistribution(t *testing.T) {
	wheel := writeTemp(t, "team_lib-1.2.0-py3-none-any.whl", zipOf(t, map[string]string{
		"team_lib/__init__.py":                  "",
		"team_lib-1.2.0.dist-info/METADATA":     wheelMetadata,
		"vendored/other-0.1.dist-info/METADATA": "Name: other\nVersion: 0.1\n",
	}))
	meta, err := readPypiDistribution(wheel)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "team-lib" || meta.Version != "1.2.0" || meta.FileType != "bdist_wheel" ||
		meta.RequiresPython != ">=3.10" || meta.Summary != "Team helpers" ||
		!slices.Equal(meta.RequiresDist, []string{"requests>=2.31", `pydantic<3; extra == "models"`}) {
		t.Errorf("wheel metadata = %+v", meta)
	}

	sdist := writeTemp(t, "team_lib-1.2.0.tar.gz", tarGz(t, map[string]string{
		"team_lib-1.2.0/PKG-INFO":                       wheelMetadata,
		"team_lib-1.2.0/src/team_lib.egg-info/PKG-INFO": "Name: wrong\nVersion: 0\n",
	}))
	if meta, err = readPypiDistribution(sdist); err != nil || meta.FileType != "sdist" || meta.Name != "team-lib" {
		t.Errorf("sdist metadata = %+v, %v", meta, err)
	}

	if _, err := readPypiDistribution(writeTemp(t, "x.whl", zipOf(t, map[string]string{"x/__init__.py": ""}))); err == nil {
		t.Error("a wheel without METADATA was accepted")
	}
	if _, err := readPypiDistribution(writeTemp(t, "x.egg", []byte("x"))); err == nil {
		t.Error("an egg was accepted")
	}
}

func TestResolveRepo(t *testing.T) {
	for in, want := range map[string]string{
		"team/app":                   "team/app",
		"pkg/maven/com/example/auth": "pkg/maven/com/example/auth",
		"com.example:auth":           "pkg/maven/com/example/auth",
		"maven:bf.kgmadev:thil-sdk":  "pkg/maven/bf/kgmadev/thil-sdk",
		"@team/auth":                 "pkg/npm/scoped/team/auth",
		"npm:@team/auth":             "pkg/npm/scoped/team/auth",
		"npm:left-pad":               "pkg/npm/plain/left-pad",
		"pypi:Team_Lib":              "pkg/pypi/team-lib",
		"cargo:my-lib":               "pkg/cargo/my-lib",
	} {
		got, err := resolveRepo(in)
		if err != nil || got != want {
			t.Errorf("resolveRepo(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"com.example:", "a:b:c", "npm:a/b", "@team", "cargo:My Lib"} {
		if got, err := resolveRepo(bad); err == nil {
			t.Errorf("resolveRepo(%q) = %q, want an error", bad, got)
		}
	}
}

func TestPublishRefusesWhatItCannotPlace(t *testing.T) {
	p := &Publisher{Server: "http://127.0.0.1:1", Username: "u", Password: "p"}
	jar := writeTemp(t, "auth-1.0.0.jar", []byte("jar"))
	pom := writeTemp(t, "auth-1.0.0.pom", []byte(`<project><groupId>a</groupId><artifactId>auth</artifactId><version>1.0.0</version></project>`))
	for name, files := range map[string][]string{
		"jar without pom": {jar},
		"two poms":        {pom, pom},
		"foreign jar":     {pom, writeTemp(t, "other-2.0.jar", []byte("x"))},
		"crate":           {writeTemp(t, "my-lib-1.0.0.crate", []byte("x"))},
	} {
		// Nothing listens on the server: an error that is not a refusal
		// would be a connection error.
		err := p.Publish(files, "latest")
		if err == nil || strings.Contains(err.Error(), "connect") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFailOn(t *testing.T) {
	s := Scan{Name: "team/app", Reference: "1.0", Status: "succeeded", MediumCount: 2}
	for threshold, fails := range map[string]bool{"": false, "critical": false, "high": false, "medium": true, "LOW": true} {
		if err := checkFailOn(s, threshold); (err != nil) != fails {
			t.Errorf("--fail-on %q with 2 medium: %v", threshold, err)
		}
	}
	if _, err := severityRank("severe"); err == nil {
		t.Error("an unknown severity was accepted")
	}
}

func TestReportNameStaysInTheCurrentDirectory(t *testing.T) {
	for header, want := range map[string]string{
		`attachment; filename="dockyard-scan-team-app-1.0.pdf"`: "dockyard-scan-team-app-1.0.pdf",
		`attachment; filename="../../etc/passwd"`:               "passwd",
		`attachment; filename="/"`:                              "dockyard-scan-7.pdf",
		``:                                                      "dockyard-scan-7.pdf",
	} {
		if got := reportName(header, "7", "pdf"); got != want {
			t.Errorf("reportName(%q) = %q, want %q", header, got, want)
		}
	}
}
