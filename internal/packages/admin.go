package packages

import (
	"errors"
	"net/http"
	"slices"

	"dockyard/internal/auth"
	"dockyard/internal/reference"
	"dockyard/internal/store"

	"github.com/labstack/echo/v4"
)

// Admin serves the console's Libraries page. A nil service means the feature
// is off: the list then says so instead of failing.
type Admin struct {
	svc       *Service
	publicURL string
	cached    Cached
}

// Cached tells the console which public registries are cached here.
type Cached struct {
	Maven bool `json:"maven"`
	Npm   bool `json:"npm"`
	Pypi  bool `json:"pypi"`
}

func NewAdmin(svc *Service, publicURL string, cached Cached) *Admin {
	return &Admin{svc: svc, publicURL: publicURL, cached: cached}
}

// Summary is one library in the list.
type Summary struct {
	Format    string `json:"format"`
	Name      string `json:"name"`
	Repo      string `json:"repo"`
	Latest    string `json:"latest"`
	Versions  int    `json:"versions"`
	Size      int64  `json:"size_bytes"`
	UpdatedAt string `json:"updated_at"`
}

// Version is one version with its files.
type Version struct {
	Version   string              `json:"version"`
	Tags      []string            `json:"tags"`
	Size      int64               `json:"size_bytes"`
	CreatedAt string              `json:"created_at"`
	CreatedBy string              `json:"created_by"`
	Files     []store.PackageFile `json:"files"`
}

// List — GET /api/admin/packages
func (a *Admin) List(c echo.Context) error {
	if a.svc == nil {
		return c.JSON(http.StatusOK, map[string]any{"enabled": false, "public_url": "", "packages": []Summary{}, "total": 0, "cached": a.cached})
	}
	rows, err := a.svc.db.ListPackageVersions()
	if err != nil {
		return fail(c, err)
	}
	out := []Summary{}
	var versions []string // of the library being summed up
	for i, row := range rows {
		if !auth.CanAccessRepo(c, row.Repo) {
			continue
		}
		if len(out) == 0 || out[len(out)-1].Repo != row.Repo {
			out = append(out, Summary{Format: row.Format, Name: row.Name, Repo: row.Repo})
			versions = nil
		}
		sum := &out[len(out)-1]
		sum.Versions++
		sum.Size += row.Size
		sum.UpdatedAt = max(sum.UpdatedAt, row.CreatedAt)
		versions = append(versions, row.Version)
		if i == len(rows)-1 || rows[i+1].Repo != row.Repo {
			if sum.Latest, err = a.latest(sum, versions); err != nil {
				return fail(c, err)
			}
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"enabled": true, "public_url": a.publicURL, "packages": out, "total": len(out), "cached": a.cached})
}

// latest is what an install without a version gets: npm's dist-tag, else the
// highest version.
func (a *Admin) latest(sum *Summary, versions []string) (string, error) {
	if sum.Format == string(reference.FormatNpm) {
		tags, err := a.svc.db.PackageTags(sum.Repo)
		if err != nil || tags["latest"] != "" {
			return tags["latest"], err
		}
	}
	return highestVersion(sum.Format, versions), nil
}

// Versions — GET /api/admin/packages/versions?name=<repo>, newest first.
func (a *Admin) Versions(c echo.Context) error {
	if a.svc == nil {
		return disabled(c)
	}
	repo := c.QueryParam("name")
	files, err := a.svc.db.PackageFiles(repo)
	if err != nil {
		return fail(c, err)
	}
	if len(files) == 0 {
		return fail(c, ErrNotFound)
	}
	byVersion := map[string]*Version{}
	order := []string{}
	for _, f := range files {
		v := byVersion[f.Version]
		if v == nil {
			v = &Version{Version: f.Version, Tags: []string{}, CreatedAt: f.CreatedAt, CreatedBy: f.CreatedBy}
			byVersion[f.Version] = v
			order = append(order, f.Version)
		}
		v.Size += f.Size
		v.Files = append(v.Files, f)
	}
	if files[0].Format == string(reference.FormatNpm) {
		tags, err := a.svc.distTags(repo, files)
		if err != nil {
			return fail(c, err)
		}
		for tag, version := range tags {
			if v := byVersion[version]; v != nil {
				v.Tags = append(v.Tags, tag)
				slices.Sort(v.Tags)
			}
		}
	}
	if files[0].Format == string(reference.FormatCargo) {
		tags, err := a.svc.db.PackageTags(repo)
		if err != nil {
			return fail(c, err)
		}
		for tag, version := range tags {
			if v := byVersion[version]; v != nil && tag == cargoYankTag+version {
				v.Tags = append(v.Tags, "yanked")
			}
		}
	}
	compare := versionOrder(files[0].Format)
	slices.SortFunc(order, func(x, y string) int { return compare(y, x) })
	out := make([]*Version, len(order))
	for i, version := range order {
		out[i] = byVersion[version]
	}
	return c.JSON(http.StatusOK, map[string]any{
		"format": files[0].Format, "name": files[0].Name, "repo": repo, "versions": out,
	})
}

// Delete — DELETE /api/admin/packages/versions?name=<repo>&version= (admin).
func (a *Admin) Delete(c echo.Context) error {
	if a.svc == nil {
		return disabled(c)
	}
	repo, version := c.QueryParam("name"), c.QueryParam("version")
	if !reference.IsPackageRepo(repo) || reference.CheckPackageVersion(version) != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "params 'name' and 'version' must name a library version"})
	}
	if err := a.svc.DeleteVersion(repo, version); err != nil {
		return fail(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// Reindex — POST /api/admin/packages/reindex (admin). Rebuilds the index from
// storage, e.g. after restoring a volume without its database.
func (a *Admin) Reindex(c echo.Context) error {
	if a.svc == nil {
		return disabled(c)
	}
	versions, err := a.svc.Reindex()
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, map[string]int{"versions": versions})
}

func disabled(c echo.Context) error {
	return c.JSON(http.StatusNotFound, map[string]string{"error": "libraries are off: set PACKAGES_ENABLED=true"})
}

func fail(c echo.Context, err error) error {
	status := http.StatusInternalServerError
	if errors.Is(err, ErrNotFound) {
		status = http.StatusNotFound
	}
	return c.JSON(status, map[string]string{"error": err.Error()})
}
