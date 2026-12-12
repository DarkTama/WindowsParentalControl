package tunnel

import "net/http"

// chatTarget is where "/" sends a visitor. The query string is kept, because
// a push click arrives as /?conv=<id>.
func chatTarget(r *http.Request, to string) string {
	if q := r.URL.RawQuery; q != "" {
		return to + "?" + q
	}
	return to
}
