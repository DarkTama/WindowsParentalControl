package tunnel

import "net/http"

// ChatEnabled tells whether the family chat is switched on (the admin's
// chat_enabled setting, forwarded by the PC). Nil or false keeps the project 4
// routing: admin to /admin, a linked child to /request. The family adapter sets it.
var ChatEnabled func() bool

func chatOn() bool { return ChatEnabled != nil && ChatEnabled() }

// chatTarget is where "/" sends a visitor. The query string is kept, because
// a push click arrives as /?conv=<id>.
func chatTarget(r *http.Request, to string) string {
	if q := r.URL.RawQuery; q != "" {
		return to + "?" + q
	}
	return to
}
