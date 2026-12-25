package scan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var (
	// name[extras] (specifiers) ; marker — the parentheses are an old form.
	pypiRequirement = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)\s*(?:\[[^\]]*\])?\s*\(?([^;)@]*)\)?\s*(?:;(.*))?$`)
	pypiLowerBound  = regexp.MustCompile(`^(?:===|==|~=|>=)\s*([0-9][0-9A-Za-z.]*?)(?:\.\*)?$`)
	pypiExtra       = regexp.MustCompile(`\bextra\s*==`)
	crateName       = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// pypiLock writes the requirements of a Python package as the pinned list
// trivy reads, at the lowest version each accepts. Those of optional extras
// are left out: a plain install does not bring them.
func pypiLock(metadata []byte) ([]byte, error) {
	var meta struct {
		RequiresDist []string `json:"requires_dist"`
	}
	if err := json.Unmarshal(metadata, &meta); err != nil {
		return nil, fmt.Errorf("scan: package metadata: %w", err)
	}
	var out bytes.Buffer
	for _, line := range meta.RequiresDist {
		m := pypiRequirement.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil || pypiExtra.MatchString(m[3]) {
			continue
		}
		for spec := range strings.SplitSeq(m[2], ",") {
			if v := pypiLowerBound.FindStringSubmatch(strings.TrimSpace(spec)); v != nil {
				fmt.Fprintf(&out, "%s==%s\n", m[1], v[1])
				break
			}
		}
	}
	return out.Bytes(), nil
}

// cargoLock writes the requirements of a crate as the lockfile trivy reads,
// at the lowest version each accepts. Test-only dependencies are left out.
func cargoLock(entry []byte) ([]byte, error) {
	var meta struct {
		Deps []struct {
			Name    string  `json:"name"`
			Package *string `json:"package"`
			Req     string  `json:"req"`
			Kind    string  `json:"kind"`
		} `json:"deps"`
	}
	if err := json.Unmarshal(entry, &meta); err != nil {
		return nil, fmt.Errorf("scan: crate description: %w", err)
	}
	var out bytes.Buffer
	out.WriteString("version = 3\n")
	for _, d := range meta.Deps {
		name := d.Name
		if d.Package != nil {
			name = *d.Package
		}
		// Cargo writes ranges like npm, separated by commas.
		version := lowestVersion(strings.ReplaceAll(d.Req, ",", " "))
		if d.Kind == "dev" || version == "" || !crateName.MatchString(name) {
			continue
		}
		fmt.Fprintf(&out, "\n[[package]]\nname = %q\nversion = %q\n", name, version)
	}
	return out.Bytes(), nil
}
