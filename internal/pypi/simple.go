// Package pypi reads and writes the "simple" project page of Python package
// indexes (PEP 503 in HTML, PEP 691 in JSON), for the private packages and
// for the cache of the public ones.
package pypi

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
)

// JSONType is the page's JSON form, which pip and uv ask for first.
const JSONType = "application/vnd.pypi.simple.v1+json"

type Project struct {
	Meta struct {
		APIVersion string `json:"api-version"`
	} `json:"meta"`
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
	Files    []File   `json:"files"`
}

type File struct {
	Filename       string            `json:"filename"`
	URL            string            `json:"url"`
	Hashes         map[string]string `json:"hashes"`
	RequiresPython string            `json:"requires-python,omitempty"`
	Size           int64             `json:"size"`
	UploadTime     string            `json:"upload-time,omitempty"`
	// CoreMetadata: false, true or its hashes, when <url>.metadata exists.
	CoreMetadata any `json:"core-metadata,omitempty"`
	// Yanked: false, true or the reason.
	Yanked any `json:"yanked,omitempty"`
}

// MetadataSHA256 returns the checksum of <file>.metadata; ok is false when
// the index does not serve that file.
func (f File) MetadataSHA256() (sum string, ok bool) {
	switch v := f.CoreMetadata.(type) {
	case bool:
		return "", v
	case map[string]any:
		sum, _ = v["sha256"].(string)
		return sum, true
	}
	return "", false
}

var page = template.Must(template.New("simple").Funcs(template.FuncMap{
	"metadata": func(f File) string {
		sum, ok := f.MetadataSHA256()
		switch {
		case !ok:
			return ""
		case sum == "":
			return "true"
		}
		return "sha256=" + sum
	},
	"yanked": func(f File) bool { return f.Yanked != nil && f.Yanked != false },
	"reason": func(f File) string { s, _ := f.Yanked.(string); return s },
}).Parse(`<!DOCTYPE html>
<html><head><meta name="pypi:repository-version" content="1.1"><title>{{.Name}}</title></head><body>
{{range .Files}}<a href="{{.URL}}{{with .Hashes.sha256}}#sha256={{.}}{{end}}"{{with .RequiresPython}} data-requires-python="{{.}}"{{end}}{{with metadata .}} data-core-metadata="{{.}}"{{end}}{{if yanked .}} data-yanked="{{reason .}}"{{end}}>{{.Filename}}</a><br>
{{end}}</body></html>
`))

// Write answers with the page, in the form the client asked for.
func Write(w http.ResponseWriter, r *http.Request, p Project) error {
	p.Meta.APIVersion = "1.1"
	w.Header().Set("Vary", "Accept")
	if strings.Contains(r.Header.Get("Accept"), JSONType) {
		w.Header().Set("Content-Type", JSONType)
		return json.NewEncoder(w).Encode(p)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	return page.Execute(w, p)
}
