package upstream

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"dockyard/internal/pypi"
	"dockyard/internal/reference"
)

// Python's index and its files live on two hosts, and nothing in the address
// of a file tells its project. So files are served here under their project's
// name, and their real address and checksum come from the project's page.

var (
	pypiName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	pypiFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+!-]*$`)
)

const pypiMetadata = ".metadata" // PEP 658: a wheel's metadata, next to it

func (c *Cache) parsePypi(p string) (request, error) {
	if project, ok := strings.CutPrefix(p, "simple/"); ok {
		project = strings.TrimSuffix(project, "/")
		if !pypiName.MatchString(project) {
			return request{}, errNotFound
		}
		return c.pypiPage(reference.PypiName(project)), nil
	}
	project, file, ok := strings.Cut(strings.TrimPrefix(p, "files/"), "/")
	if !ok || !strings.HasPrefix(p, "files/") || !pypiName.MatchString(project) || !pypiFile.MatchString(file) {
		return request{}, errNotFound
	}
	return request{format: "pypi", name: reference.PypiName(project), file: file, mime: "application/octet-stream"}, nil
}

func (c *Cache) pypiPage(name string) request {
	return request{format: "pypi", name: name, list: true, remote: c.cfg.Pypi + "/simple/" + name + "/"}
}

// pypiProject reads a project's page through the cache.
func (c *Cache) pypiProject(name string) (pypi.Project, error) {
	var project pypi.Project
	f, err := c.open(c.pypiPage(name))
	if err != nil {
		return project, err
	}
	defer func() { _ = f.Close() }()
	c.lists <- struct{}{} // some pages are megabytes
	defer func() { <-c.lists }()
	err = json.NewDecoder(f).Decode(&project)
	return project, err
}

// servePypiPage points every file of the page back here.
func (c *Cache) servePypiPage(w http.ResponseWriter, r *http.Request, name string) error {
	project, err := c.pypiProject(name)
	if err != nil {
		return err
	}
	files := project.Files[:0]
	for _, f := range project.Files {
		if !pypiFile.MatchString(f.Filename) {
			continue
		}
		f.URL = c.cfg.PublicURL + Prefix + "pypi/files/" + name + "/" + url.PathEscape(f.Filename)
		files = append(files, f)
	}
	project.Files, project.Name = files, name
	return pypi.Write(w, r, project)
}

// locatePypi completes the request for a file with its address and checksum.
func (c *Cache) locatePypi(req *request) error {
	project, err := c.pypiProject(req.name)
	if err != nil {
		return err
	}
	name, metadata := strings.CutSuffix(req.file, pypiMetadata)
	for _, f := range project.Files {
		if f.Filename != name {
			continue
		}
		req.remote, req.sha256 = f.URL, f.Hashes["sha256"]
		if metadata {
			sum, ok := f.MetadataSHA256()
			if !ok {
				return errNotFound
			}
			req.remote, req.sha256 = f.URL+pypiMetadata, sum
		}
		base, err := url.Parse(c.pypiPage(req.name).remote)
		if err != nil {
			return err
		}
		remote, err := base.Parse(req.remote)
		if err != nil {
			return err
		}
		if remote.Scheme != "https" && remote.Scheme != base.Scheme {
			return fmt.Errorf("%s: address refused", req.remote)
		}
		req.remote = remote.String()
		return nil
	}
	return errNotFound
}

// checkPypiPage refuses what is not a page in JSON, before it is cached: a
// proxy's sign-in page, or an index that only speaks HTML.
func checkPypiPage(resp *http.Response) error {
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), pypi.JSONType) {
		return errors.New("the public index does not serve the JSON form of PEP 691")
	}
	return nil
}
