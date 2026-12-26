package reference

import (
	"errors"
	"regexp"
	"strings"
)

var (
	ErrGoModule  = errors.New("this module path cannot be stored: it must start with a domain, such as example.com/lib, and each part be letters and digits separated by '.', '_' or '-'")
	ErrGoVersion = errors.New("invalid version: use v1.2.0 or v1.2.0-rc.1, with the leading 'v' ('+' is not supported)")
	ErrGoMajor   = errors.New("the module path and the version disagree: from v2 on, the path ends with the major version, as in example.com/lib/v2")

	reGoVersion = regexp.MustCompile(`^v(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
	reGoMajor   = regexp.MustCompile(`/v([2-9]|[1-9]\d+)$`)
)

// GoRepo maps a module to its repository. Repository names are lowercase and
// module paths are not: the exact path is kept with each version.
func GoRepo(module string) (string, error) {
	repo := "pkg/go/" + strings.ToLower(module)
	host, _, _ := strings.Cut(module, "/")
	if !strings.Contains(host, ".") || host != strings.ToLower(host) {
		return repo, ErrGoModule
	}
	if err := checkPackageRepo(repo); err != nil {
		if errors.Is(err, ErrPackageName) {
			err = ErrGoModule
		}
		return repo, err
	}
	return repo, nil
}

// CheckGoVersion reports whether version of module can be published.
func CheckGoVersion(module, version string) error {
	if !reGoVersion.MatchString(version) || !ValidTag(version) {
		return ErrGoVersion
	}
	major, _, _ := strings.Cut(version[1:], ".")
	want := ""
	if m := reGoMajor.FindStringSubmatch(module); m != nil {
		want = m[1]
	}
	if want != major && (want != "" || (major != "0" && major != "1")) {
		return ErrGoMajor
	}
	return nil
}

// unescapeGo decodes the paths go sends, where "!k" stands for "K".
func unescapeGo(s string) (string, bool) {
	var out strings.Builder
	upper := false
	for _, c := range s {
		switch {
		case upper && c >= 'a' && c <= 'z':
			out.WriteRune(c - 'a' + 'A')
			upper = false
		case upper || (c >= 'A' && c <= 'Z'):
			return "", false
		case c == '!':
			upper = true
		default:
			out.WriteRune(c)
		}
	}
	return out.String(), !upper
}

// EscapeGo is the inverse of unescapeGo.
func EscapeGo(s string) string {
	var out strings.Builder
	for _, c := range s {
		if c >= 'A' && c <= 'Z' {
			out.WriteByte('!')
			c += 'a' - 'A'
		}
		out.WriteRune(c)
	}
	return out.String()
}

func parseGo(rest string) (PackagePath, error) {
	p := PackagePath{Format: FormatGo}
	module, latest := strings.CutSuffix(rest, "/@latest")
	file := ""
	if !latest {
		var ok bool
		if module, file, ok = strings.Cut(rest, "/@v/"); !ok {
			return p, ErrPackagePath
		}
	}
	module, ok := unescapeGo(module)
	if !ok {
		return p, ErrGoModule
	}
	p.Name = module
	var err error
	if p.Repo, err = GoRepo(module); err != nil {
		return p, err
	}
	switch {
	case latest:
		p.Route = GoLatest
		return p, nil
	case file == "list":
		p.Route = GoList
		return p, nil
	}
	if file, ok = unescapeGo(file); !ok {
		return p, ErrGoVersion
	}
	for suffix, route := range map[string]PackageRoute{".info": GoInfo, ".mod": GoMod, ".zip": GoZip} {
		if version, ok := strings.CutSuffix(file, suffix); ok {
			p.Route, p.Version, p.Filename = route, version, version+".zip"
			return p, CheckGoVersion(module, version)
		}
	}
	return p, ErrPackagePath
}
