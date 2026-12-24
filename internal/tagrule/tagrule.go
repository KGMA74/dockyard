// Package tagrule keeps chosen tags immutable: once v1.2.0 is pushed, it
// names the same image for ever, as a published library version does.
package tagrule

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"dockyard/internal/auth"
	"dockyard/internal/cosign"
	"dockyard/internal/reference"
	"dockyard/internal/storage"
	"dockyard/internal/store"

	"github.com/labstack/echo/v4"
)

// ErrImmutable is returned when a push would move an immutable tag.
var ErrImmutable = errors.New("this tag is immutable and already names another image: push under a new tag")

// Rules applies the rules an admin set.
type Rules struct {
	db      *store.Store
	backend storage.Backend
	// pushing makes "is the tag free?" and the push that follows one step,
	// so two pushes of a new immutable tag cannot both succeed.
	pushing sync.Mutex
}

func New(db *store.Store, backend storage.Backend) *Rules { return &Rules{db: db, backend: backend} }

// Clients rewrite these as signatures are added; they are not versions.
var referrerTag = regexp.MustCompile(`^sha256-[0-9a-f]{64}$`)

// Immutable tells whether a rule covers a tag.
func (r *Rules) Immutable(repo, tag string) (bool, error) {
	if cosign.IsArtifactTag(tag) || referrerTag.MatchString(tag) {
		return false, nil
	}
	rules, err := r.db.ListTagRules()
	if err != nil {
		return false, err
	}
	for _, rule := range rules {
		if auth.MatchesRepo([]string{rule.RepoPattern}, repo) && auth.MatchesRepo([]string{rule.TagPattern}, tag) {
			return true, nil
		}
	}
	return false, nil
}

// Guard is called before a tag is written. It returns ErrImmutable if the tag
// must not move; otherwise release must be called once the tag is written.
// Pushing the same image again is allowed: a retried job must pass.
func (r *Rules) Guard(repo, tag, digest string) (release func(), err error) {
	release = func() {}
	if r == nil {
		return release, nil
	}
	immutable, err := r.Immutable(repo, tag)
	if err != nil || !immutable {
		return release, err
	}
	r.pushing.Lock()
	exists, err := r.backend.ManifestExists(repo, tag)
	if err == nil && exists {
		var current string
		if _, current, err = r.backend.GetManifest(repo, tag); err == nil && current != digest {
			err = ErrImmutable
		}
	}
	if err != nil {
		r.pushing.Unlock()
		return release, err
	}
	return r.pushing.Unlock, nil
}

// List — GET /api/admin/tag-rules
func (r *Rules) List(c echo.Context) error {
	rules, err := r.db.ListTagRules()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{"rules": rules, "count": len(rules)})
}

// Create — POST /api/admin/tag-rules {repo_pattern, tag_pattern}
func (r *Rules) Create(c echo.Context) error {
	var body struct {
		RepoPattern string `json:"repo_pattern"`
		TagPattern  string `json:"tag_pattern"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	body.RepoPattern, body.TagPattern = strings.TrimSpace(body.RepoPattern), strings.TrimSpace(body.TagPattern)
	probe := func(p string) string { return strings.ReplaceAll(p, "*", "x") }
	if !reference.ValidName(probe(body.RepoPattern)) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "repo_pattern must be a repository name, with * as wildcard"})
	}
	if reference.CheckTag(probe(body.TagPattern)) != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "tag_pattern must be a tag, with * as wildcard, e.g. v*"})
	}
	rule, err := r.db.CreateTagRule(body.RepoPattern, body.TagPattern)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusCreated, rule)
}

// Delete — DELETE /api/admin/tag-rules/:id
func (r *Rules) Delete(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid rule id"})
	}
	switch err := r.db.DeleteTagRule(id); {
	case errors.Is(err, store.ErrTagRuleNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": err.Error()})
	case err != nil:
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]string{"message": fmt.Sprintf("rule %d deleted", id)})
}
