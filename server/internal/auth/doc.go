// Package auth will hold passkeys, admin sessions, CSRF and enrolment tokens (Task 4).
package auth

import (
	"net/http"

	_ "github.com/go-webauthn/webauthn/webauthn" // pinned here; Task 4 uses it for real

	"github.com/darktama/parentalcontrol/server/internal/app"
)

// Register mounts the auth routes. Task 4 fills it in.
func Register(mux *http.ServeMux, d app.Deps) {}
