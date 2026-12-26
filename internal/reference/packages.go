package reference

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
)

// Libraries (Maven, npm, PyPI, Cargo, Composer, Go) are stored as OCI manifests in repositories under
// "pkg/", one repository per library and one tag per version. That namespace
// is reserved: images cannot be pushed there, and the image views, retention
// and /v2 leave it alone.

// PackageFormat is a library ecosystem.
type PackageFormat string

const (
	FormatMaven    PackageFormat = "maven"
	FormatNpm      PackageFormat = "npm"
	FormatPypi     PackageFormat = "pypi"
	FormatCargo    PackageFormat = "cargo"
	FormatComposer PackageFormat = "composer"
	FormatGo       PackageFormat = "go"
)

// ReservedNamespace is the first path component of every library repository.
const ReservedNamespace = "pkg"

// IsReserved reports whether name lies in the namespace kept for libraries.
func IsReserved(name string) bool {
	return name == ReservedNamespace || strings.HasPrefix(name, ReservedNamespace+"/")
}

// IsPackageRepo reports whether name is where a library is stored. Narrower
// than IsReserved: it also holds when the feature is off, without hiding an
// image somebody named pkg/something before the namespace was reserved.
func IsPackageRepo(name string) bool {
	for _, format := range []PackageFormat{FormatMaven, FormatNpm, FormatPypi, FormatCargo, FormatComposer, FormatGo} {
		if strings.HasPrefix(name, ReservedNamespace+"/"+string(format)+"/") {
			return true
		}
	}
	return false
}

// PackageRoute identifies what a library request addresses.
type PackageRoute int

const (
	PackageUnknown     PackageRoute = iota
	MavenFile                       // <group>/<artifact>/<version>/<file>
	MavenFileChecksum               // …/<file>.sha1 (.md5, .sha256, .sha512)
	MavenMetadata                   // <group>/<artifact>/maven-metadata.xml[.sha1]
	MavenMetadataWrite              // PUT of any maven-metadata.xml: ignored
	NpmPackage                      // <package>
	NpmTarball                      // <package>/-/<file>.tgz
	NpmDistTags                     // -/package/<package>/dist-tags[/<tag>]
	NpmPing                         // -/ping
	NpmWhoami                       // -/whoami
	PypiUpload                      // POST /pypi/: the package is named in the form
	PypiProject                     // simple/<project>/
	PypiFile                        // files/<project>/<version>/<file>
	CargoConfig                     // index/config.json
	CargoIndex                      // index/<prefix>/<crate>
	CargoPublish                    // PUT api/v1/crates/new: the crate is named in the body
	CargoDownload                   // api/v1/crates/<crate>/<version>/download
	CargoYank                       // DELETE api/v1/crates/<crate>/<version>/yank
	CargoSearch                     // GET api/v1/crates?q=
	CargoUnyank                     // PUT api/v1/crates/<crate>/<version>/unyank
	ComposerRoot                    // packages.json
	ComposerPackage                 // p2/<vendor>/<package>[~dev].json
	ComposerFile                    // files/<vendor>/<package>/<version>.zip
	GoList                          // <module>/@v/list
	GoLatest                        // <module>/@latest
	GoInfo                          // <module>/@v/<version>.info
	GoMod                           // <module>/@v/<version>.mod
	GoZip                           // <module>/@v/<version>.zip
)

// PackagePath is a parsed library request.
type PackagePath struct {
	Route  PackageRoute
	Format PackageFormat
	// Repo is the internal repository (pkg/…) the request reads or writes,
	// and what access rights are checked against. Empty when the request
	// touches no library (ping, whoami, ignored metadata) or names it in
	// its body (PypiUpload, CargoPublish): the handler then checks the rights.
	Repo string
	// Name is what people call the library: "bf.kgmadev:thil-starter",
	// "@kgmadev/auth".
	Name     string
	Version  string // empty for npm, which carries it in the document
	Filename string
	Checksum string // "sha1", "md5", "sha256", "sha512" or ""
	DistTag  string
	Dev      bool // Composer: only the development versions are asked for
}

// Errors describing why a library request cannot be served. Their text is
// shown to whoever runs the build.
var (
	ErrPackagePath     = errors.New("not a library path")
	ErrPackageName     = errors.New("this library name cannot be stored: each part must be letters and digits separated by '.', '_' or '-'")
	ErrPackageReserved = errors.New("this library name cannot be stored: 'tags' and 'manifests' are reserved words")
	ErrPackageVersion  = errors.New("invalid version: use letters, digits, '.', '_' and '-', at most 128 characters ('+' is not supported)")
	ErrPackageSnapshot = errors.New("-SNAPSHOT versions are not supported: publish a pre-release such as 1.0.0-rc.1 instead")
	ErrPackageDelete   = errors.New("versions are deleted from the Dockyard console, not with npm unpublish")
	ErrPackageFilename = errors.New("invalid file name: it must start with <artifact>-<version>")
)

var reFilename = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$`)

// IsPackagePath reports whether path belongs to the library endpoints.
func IsPackagePath(path string) bool {
	return strings.HasPrefix(path, "/maven/") || strings.HasPrefix(path, "/npm/") ||
		strings.HasPrefix(path, "/pypi/") || strings.HasPrefix(path, "/cargo/") ||
		strings.HasPrefix(path, "/composer/") || strings.HasPrefix(path, "/go/")
}

// ParsePackagePath is the single place a library path is turned into a
// repository. The auth middleware and the handlers both use it, like
// ParseV2Path: if they disagreed about the repository a path names, that
// disagreement would be an authorization bypass.
//
// path must be the decoded path (URL.Path). npm sends "@scope%2fname", which
// decodes to the same "@scope/name" as the tarball URLs use, and an encoded
// "../" decodes to a component the name rules refuse.
func ParsePackagePath(method, path string) (PackagePath, error) {
	if rest, ok := strings.CutPrefix(path, "/maven/"); ok {
		return parseMaven(method, rest)
	}
	if rest, ok := strings.CutPrefix(path, "/npm/"); ok {
		return parseNpm(rest)
	}
	if rest, ok := strings.CutPrefix(path, "/pypi/"); ok {
		return parsePypi(method, rest)
	}
	if rest, ok := strings.CutPrefix(path, "/cargo/"); ok {
		return parseCargo(method, rest)
	}
	if rest, ok := strings.CutPrefix(path, "/composer/"); ok {
		return parseComposer(rest)
	}
	if rest, ok := strings.CutPrefix(path, "/go/"); ok {
		return parseGo(rest)
	}
	return PackagePath{}, ErrPackagePath
}

const mavenMetadataFile = "maven-metadata.xml"

var checksumKinds = []string{"sha1", "md5", "sha256", "sha512"}

func cutChecksum(file string) (base, kind string) {
	for _, k := range checksumKinds {
		if b, ok := strings.CutSuffix(file, "."+k); ok {
			return b, k
		}
	}
	return file, ""
}

func parseMaven(method, rest string) (PackagePath, error) {
	parts := strings.Split(rest, "/")
	file, checksum := cutChecksum(parts[len(parts)-1])
	p := PackagePath{Format: FormatMaven, Checksum: checksum}

	if file == mavenMetadataFile {
		if method == http.MethodPut {
			// Clients upload this file at the end of a publication, at the
			// artifact level and, for Maven plugins, at the group level.
			// Dockyard generates it, so there is nothing to write.
			p.Route = MavenMetadataWrite
			return p, nil
		}
		if len(parts) < 3 {
			return p, ErrPackagePath
		}
		p.Route = MavenMetadata
		return p, p.setMaven(parts[:len(parts)-1])
	}

	if len(parts) < 4 {
		return p, ErrPackagePath
	}
	p.Version = parts[len(parts)-2]
	p.Filename = file
	if err := p.setMaven(parts[:len(parts)-2]); err != nil {
		return p, err
	}
	if err := CheckPackageVersion(p.Version); err != nil {
		return p, err
	}
	if strings.HasSuffix(strings.ToUpper(p.Version), "-SNAPSHOT") {
		return p, ErrPackageSnapshot
	}
	tail, ok := strings.CutPrefix(file, parts[len(parts)-3]+"-"+p.Version)
	if !ok || !reFilename.MatchString(file) || (!strings.HasPrefix(tail, ".") && !strings.HasPrefix(tail, "-")) {
		return p, ErrPackageFilename
	}
	p.Route = MavenFile
	if checksum != "" {
		p.Route = MavenFileChecksum
	}
	return p, nil
}

// setMaven fills Repo and Name from <group…>/<artifact> components.
func (p *PackagePath) setMaven(parts []string) error {
	for _, part := range parts[:len(parts)-1] {
		// A dot in a group component would make two groups share a display
		// name ("a.b" as one directory or two).
		if strings.Contains(part, ".") {
			return ErrPackageName
		}
	}
	p.Repo = "pkg/maven/" + strings.Join(parts, "/")
	p.Name = strings.Join(parts[:len(parts)-1], ".") + ":" + parts[len(parts)-1]
	return checkPackageRepo(p.Repo)
}

func parseNpm(rest string) (PackagePath, error) {
	p := PackagePath{Format: FormatNpm}
	switch rest {
	case "-/ping":
		p.Route = NpmPing
		return p, nil
	case "-/whoami":
		p.Route = NpmWhoami
		return p, nil
	}
	if tagged, ok := strings.CutPrefix(rest, "-/package/"); ok {
		name, tag, ok := strings.Cut(tagged, "/dist-tags")
		if !ok {
			return p, ErrPackagePath
		}
		if tag != "" {
			if p.DistTag, ok = strings.CutPrefix(tag, "/"); !ok || (p.DistTag != "" && !ValidDistTag(p.DistTag)) {
				return p, ErrPackagePath
			}
		}
		p.Route = NpmDistTags
		return p, p.setNpm(name)
	}
	if strings.Contains(rest, "/-rev/") {
		return p, ErrPackageDelete
	}
	if name, file, ok := strings.Cut(rest, "/-/"); ok {
		p.Route = NpmTarball
		p.Filename = file
		if err := p.setNpm(name); err != nil {
			return p, err
		}
		if !reFilename.MatchString(file) || !strings.HasSuffix(file, ".tgz") {
			return p, ErrPackageFilename
		}
		return p, nil
	}
	p.Route = NpmPackage
	return p, p.setNpm(rest)
}

func (p *PackagePath) setNpm(name string) error {
	repo, err := NpmRepo(name)
	p.Repo, p.Name = repo, name
	return err
}

// NpmRepo maps an npm package name to its internal repository. '@' is not
// allowed in repository names, hence the scoped/plain split, which also keeps
// "@a/b" and a hypothetical "a/b" apart.
func NpmRepo(name string) (string, error) {
	repo := "pkg/npm/plain/" + name
	if scoped, ok := strings.CutPrefix(name, "@"); ok {
		if strings.Count(scoped, "/") != 1 {
			return "", ErrPackageName
		}
		repo = "pkg/npm/scoped/" + scoped
	} else if strings.Contains(name, "/") {
		return "", ErrPackageName
	}
	return repo, checkPackageRepo(repo)
}

// PackageFromRepo is the inverse mapping, for rebuilding the index. A Go
// module comes back in lowercase, see GoRepo.
func PackageFromRepo(repo string) (format PackageFormat, name string, ok bool) {
	parts := strings.Split(repo, "/")
	if len(parts) < 3 || parts[0] != ReservedNamespace {
		return "", "", false
	}
	last := parts[len(parts)-1]
	switch {
	case parts[1] == "maven" && len(parts) > 3:
		return FormatMaven, strings.Join(parts[2:len(parts)-1], ".") + ":" + last, true
	case parts[1] == "npm" && parts[2] == "plain" && len(parts) == 4:
		return FormatNpm, last, true
	case parts[1] == "npm" && parts[2] == "scoped" && len(parts) == 5:
		return FormatNpm, "@" + parts[3] + "/" + last, true
	case parts[1] == "pypi" && len(parts) == 3:
		return FormatPypi, last, true
	case parts[1] == "cargo" && len(parts) == 3:
		return FormatCargo, last, true
	case parts[1] == "composer" && len(parts) == 4:
		return FormatComposer, parts[2] + "/" + last, true
	case parts[1] == "go" && strings.Contains(parts[2], "."):
		return FormatGo, strings.Join(parts[2:], "/"), true
	}
	return "", "", false
}

func checkPackageRepo(repo string) error {
	for part := range strings.SplitSeq(repo, "/") {
		// The local backend keeps a repository's tags/ and manifests/
		// directories next to nested repositories.
		if part == "tags" || part == "manifests" {
			return ErrPackageReserved
		}
	}
	if !ValidName(repo) {
		return ErrPackageName
	}
	return nil
}

// CheckPackageVersion reports whether version can be stored as a tag.
func CheckPackageVersion(version string) error {
	if !ValidTag(version) {
		return ErrPackageVersion
	}
	return nil
}

// ValidDistTag reports whether tag can name an npm dist-tag. Like npm, it
// refuses anything that could be read as a version; versions start with a
// digit, which is also how the two are told apart in storage.
func ValidDistTag(tag string) bool {
	if !ValidTag(tag) || (tag[0] >= '0' && tag[0] <= '9') {
		return false
	}
	return len(tag) < 2 || tag[0] != 'v' || tag[1] < '0' || tag[1] > '9'
}
