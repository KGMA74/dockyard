package reference

import (
	"errors"
	"testing"
)

func TestParsePackagePath(t *testing.T) {
	cases := []struct {
		method, path string
		want         PackagePath
	}{
		{"GET", "/maven/bf/kgmadev/thil-starter/1.0.0/thil-starter-1.0.0.jar",
			PackagePath{Route: MavenFile, Format: FormatMaven, Repo: "pkg/maven/bf/kgmadev/thil-starter", Name: "bf.kgmadev:thil-starter", Version: "1.0.0", Filename: "thil-starter-1.0.0.jar"}},
		{"PUT", "/maven/bf/kgmadev/thil-starter/1.0.0/thil-starter-1.0.0-sources.jar.sha512",
			PackagePath{Route: MavenFileChecksum, Format: FormatMaven, Repo: "pkg/maven/bf/kgmadev/thil-starter", Name: "bf.kgmadev:thil-starter", Version: "1.0.0", Filename: "thil-starter-1.0.0-sources.jar", Checksum: "sha512"}},
		{"GET", "/maven/bf/kgmadev/thil-starter/maven-metadata.xml.sha1",
			PackagePath{Route: MavenMetadata, Format: FormatMaven, Repo: "pkg/maven/bf/kgmadev/thil-starter", Name: "bf.kgmadev:thil-starter", Checksum: "sha1"}},
		{"PUT", "/maven/bf/kgmadev/maven-metadata.xml", PackagePath{Route: MavenMetadataWrite, Format: FormatMaven}},
		{"GET", "/npm/@kgmadev/auth",
			PackagePath{Route: NpmPackage, Format: FormatNpm, Repo: "pkg/npm/scoped/kgmadev/auth", Name: "@kgmadev/auth"}},
		{"GET", "/npm/auth/-/auth-1.0.0.tgz",
			PackagePath{Route: NpmTarball, Format: FormatNpm, Repo: "pkg/npm/plain/auth", Name: "auth", Filename: "auth-1.0.0.tgz"}},
		{"PUT", "/npm/-/package/@kgmadev/auth/dist-tags/beta",
			PackagePath{Route: NpmDistTags, Format: FormatNpm, Repo: "pkg/npm/scoped/kgmadev/auth", Name: "@kgmadev/auth", DistTag: "beta"}},
		{"GET", "/npm/-/whoami", PackagePath{Route: NpmWhoami, Format: FormatNpm}},
	}
	for _, c := range cases {
		got, err := ParsePackagePath(c.method, c.path)
		if err != nil || got != c.want {
			t.Errorf("ParsePackagePath(%s %s)\n got %+v, %v\nwant %+v", c.method, c.path, got, err, c.want)
		}
		if got.Repo != "" {
			format, name, ok := PackageFromRepo(got.Repo)
			if !ok || format != got.Format || name != got.Name {
				t.Errorf("PackageFromRepo(%s) = %s %s %v", got.Repo, format, name, ok)
			}
		}
	}
}

func TestParsePackagePathRefuses(t *testing.T) {
	cases := map[string]error{
		"/maven/bf/lib/1.0+build/lib-1.0+build.jar":            ErrPackageVersion,
		"/maven/bf/lib/1.0-SNAPSHOT/lib-1.0-SNAPSHOT.jar":      ErrPackageSnapshot,
		"/maven/bf/tags/lib/1.0/lib-1.0.jar":                   ErrPackageReserved,
		"/maven/bf/manifests/1.0/manifests-1.0.jar":            ErrPackageReserved,
		"/maven/bf/lib/1.0/other-1.0.jar":                      ErrPackageFilename,
		"/maven/bf/lib/1.0/lib-1.0.1.jar.exe.":                 nil, // "lib-1.0" + ".1.jar.exe.": odd, harmless
		"/maven/bf/lib/1.0/lib-1.0evil.jar":                    ErrPackageFilename,
		"/maven/bf/kgmadev/../../../npm/plain/x/1.0/x-1.0.jar": ErrPackageName,
		"/maven/lib/1.0/lib-1.0.jar":                           ErrPackagePath,
		"/maven/a.b/lib/1.0/lib-1.0.jar":                       ErrPackageName,
		"/npm/@kgmadev/../../maven/x":                          ErrPackageName,
		"/npm/@kgmadev/_":                                      ErrPackageName,
		"/npm/a/b":                                             ErrPackageName,
		"/npm/@a/tags":                                         ErrPackageReserved,
		"/npm/@a/b/-rev/1":                                     ErrPackageDelete,
		"/npm/":                                                ErrPackageName,
		"/npm/a/-/../../x.tgz":                                 ErrPackageFilename,
		"/npm/-/package/a/dist-tags/1.0.0":                     ErrPackagePath,
	}
	for path, want := range cases {
		if _, err := ParsePackagePath("GET", path); !errors.Is(err, want) {
			t.Errorf("ParsePackagePath(%s) = %v, want %v", path, err, want)
		}
	}
}

func TestPackageNamespace(t *testing.T) {
	if !IsReserved("pkg/x") || !IsReserved("pkg") || IsReserved("pkgs/x") {
		t.Error("IsReserved")
	}
	if !IsPackageRepo("pkg/npm/plain/x") || IsPackageRepo("pkg/x") {
		t.Error("IsPackageRepo")
	}
}

func TestPackageRepo(t *testing.T) {
	for name, want := range map[string]string{
		"bf.kgmadev:auth": "pkg/maven/bf/kgmadev/auth",
		"@kgmadev/auth":   "pkg/npm/scoped/kgmadev/auth",
		"auth":            "pkg/npm/plain/auth",
	} {
		if got, ok := PackageRepo(name); !ok || got != want {
			t.Errorf("PackageRepo(%q) = %q, %v, want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"team/app", ""} {
		if repo, ok := PackageRepo(name); ok && name != "" {
			t.Errorf("PackageRepo(%q) = %q, want none", name, repo)
		}
	}
}
