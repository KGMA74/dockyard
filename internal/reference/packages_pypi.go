package reference

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
)

var (
	ErrPypiVersion  = errors.New("this version cannot be published: use the normalized form of PEP 440, such as 1.2.0, 1.2.0rc1 or 1.2.0.dev3 (local versions with '+' and epochs with '!' are not supported)")
	ErrPypiFilename = errors.New("invalid file name: a wheel (<name>-<version>-….whl) or a source archive (<name>-<version>.tar.gz) whose name and version match the package is expected")

	rePypiSeparators = regexp.MustCompile(`[-_.]+`)
	rePypiVersion    = regexp.MustCompile(`^(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*))*(?:(?:a|b|rc)(?:0|[1-9]\d*))?(?:\.post(?:0|[1-9]\d*))?(?:\.dev(?:0|[1-9]\d*))?$`)
)

// PypiName is the normalized form of a Python project name (PEP 503): the
// installers treat My_Lib, my.lib and my-lib as one project.
func PypiName(name string) string {
	return strings.ToLower(rePypiSeparators.ReplaceAllString(name, "-"))
}

// PypiRepo maps a Python project, however it is spelled, to its repository.
func PypiRepo(name string) (string, error) {
	repo := "pkg/pypi/" + PypiName(name)
	if strings.Contains(name, "/") {
		return repo, ErrPackageName
	}
	return repo, checkPackageRepo(repo)
}

// CheckPypiVersion accepts one spelling per version, or 1.0-rc1 and 1.0rc1
// could be published side by side with different content.
func CheckPypiVersion(version string) error {
	if !rePypiVersion.MatchString(version) || !ValidTag(version) {
		return ErrPypiVersion
	}
	return nil
}

// CheckPypiFilename verifies that a file belongs to the version it is
// published under: installers read the name and the version from it.
func CheckPypiFilename(file, name, version string) error {
	if !reFilename.MatchString(file) {
		return ErrPypiFilename
	}
	var project, release string
	if wheel, ok := strings.CutSuffix(file, ".whl"); ok {
		parts := strings.Split(wheel, "-") // name-version[-build]-python-abi-platform
		if len(parts) != 5 && len(parts) != 6 {
			return ErrPypiFilename
		}
		project, release = parts[0], parts[1]
	} else {
		base, ok := strings.CutSuffix(file, ".tar.gz")
		if !ok {
			if base, ok = strings.CutSuffix(file, ".zip"); !ok {
				return ErrPypiFilename
			}
		}
		i := strings.LastIndex(base, "-")
		if i < 0 {
			return ErrPypiFilename
		}
		project, release = base[:i], base[i+1:]
	}
	if PypiName(project) != PypiName(name) || release != version {
		return ErrPypiFilename
	}
	return nil
}

func parsePypi(method, rest string) (PackagePath, error) {
	p := PackagePath{Format: FormatPypi}
	if rest == "" && method == http.MethodPost {
		p.Route = PypiUpload
		return p, nil
	}
	if project, ok := strings.CutPrefix(rest, "simple/"); ok {
		p.Route = PypiProject
		return p, p.setPypi(strings.TrimSuffix(project, "/"))
	}
	if file, ok := strings.CutPrefix(rest, "files/"); ok {
		parts := strings.Split(file, "/")
		if len(parts) != 3 {
			return p, ErrPackagePath
		}
		p.Route, p.Version, p.Filename = PypiFile, parts[1], parts[2]
		if err := p.setPypi(parts[0]); err != nil {
			return p, err
		}
		if err := CheckPypiVersion(p.Version); err != nil {
			return p, err
		}
		return p, CheckPypiFilename(p.Filename, p.Name, p.Version)
	}
	return p, ErrPackagePath
}

func (p *PackagePath) setPypi(name string) (err error) {
	p.Name = PypiName(name)
	p.Repo, err = PypiRepo(name)
	return err
}
