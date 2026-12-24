package v2

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

// page sorts a listing and cuts it as ?n= and ?last= ask, announcing the rest
// in a Link header. Without n the whole list is returned, as before.
func page(w http.ResponseWriter, r *http.Request, all []string) ([]string, bool) {
	slices.Sort(all)
	q := r.URL.Query()
	if last := q.Get("last"); last != "" {
		at, found := slices.BinarySearch(all, last)
		if found {
			at++
		}
		all = all[at:]
	}
	if !q.Has("n") {
		return all, true
	}
	n, err := strconv.Atoi(q.Get("n"))
	if err != nil || n < 0 {
		registryError(w, http.StatusBadRequest, "PAGINATION_NUMBER_INVALID", "n must be a positive number")
		return nil, false
	}
	if n >= len(all) {
		return all, true
	}
	if n > 0 {
		next := url.Values{"n": {strconv.Itoa(n)}, "last": {all[n-1]}}
		w.Header().Set("Link", fmt.Sprintf(`<%s?%s>; rel="next"`, r.URL.EscapedPath(), next.Encode()))
	}
	return all[:n], true
}
