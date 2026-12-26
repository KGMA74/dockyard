package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dockyard/internal/cli"
)

// TestCLIPublishesLibraries runs dockyard-cli libraries publish against a
// real server: what the CLI sends must be what Gradle, npm and twine send.
func TestCLIPublishesLibraries(t *testing.T) {
	l := newLibServer(t, nil)
	dir := t.TempDir()
	file := func(name string, body []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var out bytes.Buffer
	p := &cli.Publisher{Server: l.url, Username: l.root.user, Password: l.root.pass, Out: &out}

	// Maven: the generated POM, the jar and its sources.
	pom := file("pom-default.xml", []byte(`<project><groupId>bf.kgmadev</groupId><artifactId>thil-sdk</artifactId><version>1.0.0</version>
		<dependencies><dependency><groupId>com.nimbusds</groupId><artifactId>nimbus-jose-jwt</artifactId><version>9.37</version></dependency></dependencies></project>`))
	jar := file("thil-sdk-1.0.0.jar", []byte("jar bytes"))
	sources := file("thil-sdk-1.0.0-sources.jar", []byte("sources bytes"))
	if err := p.Publish([]string{pom, jar, sources}, ""); err != nil {
		t.Fatal(err)
	}
	if got := l.want(200, "GET", "/maven/bf/kgmadev/thil-sdk/1.0.0/thil-sdk-1.0.0.jar", l.root, nil); got != "jar bytes" {
		t.Errorf("jar = %q", got)
	}
	if meta := l.want(200, "GET", "/maven/bf/kgmadev/thil-sdk/maven-metadata.xml", l.root, nil); !strings.Contains(meta, "<version>1.0.0</version>") {
		t.Errorf("metadata = %s", meta)
	}
	if doc, err := l.svc.DependencyDocument("pkg/maven/bf/kgmadev/thil-sdk", "1.0.0"); err != nil || !strings.Contains(string(doc), "nimbus-jose-jwt") {
		t.Errorf("the scanner would not see the POM's dependencies: %s, %v", doc, err)
	}

	// npm: a tarball as npm pack makes it, on a beta dist-tag.
	tgz := file("team-auth-2.0.0.tgz", tarGzOf(t, map[string]string{
		"package/package.json": `{"name":"@team/auth","version":"2.0.0","dependencies":{"jose":"^5.0.0"}}`,
		"package/index.js":     "module.exports = {}",
	}))
	if err := p.Publish([]string{tgz}, "beta"); err != nil {
		t.Fatal(err)
	}
	doc := l.want(200, "GET", "/npm/@team%2fauth", l.root, nil)
	if !strings.Contains(doc, `"beta":"2.0.0"`) || !strings.Contains(doc, `"jose":"^5.0.0"`) {
		t.Errorf("npm document = %s", doc)
	}

	// PyPI: a wheel, its dependencies read from METADATA.
	wheel := file("team_lib-1.2.0-py3-none-any.whl", zipArchive(t, map[string]string{
		"team_lib/__init__.py": "",
		"team_lib-1.2.0.dist-info/METADATA": "Metadata-Version: 2.1\nName: team-lib\nVersion: 1.2.0\n" +
			"Requires-Python: >=3.10\nRequires-Dist: requests>=2.31\n\nREADME\n",
	}))
	if err := p.Publish([]string{wheel}, ""); err != nil {
		t.Fatal(err)
	}
	files, _ := l.simple(l.root, "team-lib")
	if len(files) != 1 || files[0]["requires-python"] != ">=3.10" {
		t.Errorf("simple files = %v", files)
	}
	if deps, err := l.svc.DependencyDocument("pkg/pypi/team-lib", "1.2.0"); err != nil || !strings.Contains(string(deps), "requests") {
		t.Errorf("dependencies = %s, %v", deps, err)
	}

	for _, want := range []string{"bf.kgmadev:thil-sdk:1.0.0 (3 files)", "@team/auth@2.0.0 (dist-tag beta)", "team-lib 1.2.0"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}

	// Rights are the server's: a reader cannot publish, the CLI says why.
	reader := l.robot("reader", "reader", "pkg/*")
	denied := &cli.Publisher{Server: l.url, Username: reader.user, Password: reader.pass}
	if err := denied.Publish([]string{tgz}, ""); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("reader publish = %v", err)
	}
}

func tarGzOf(t *testing.T, files map[string]string) []byte {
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

func zipArchive(t *testing.T, files map[string]string) []byte {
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
