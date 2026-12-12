package family

import (
	"net/http"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
)

// AppName and AppIconFile are placeholders (owner decision 40 is open): the
// working name and the current icon. Everything user-visible that needs the
// product name reads it from here or from the i18n files; replace both in one
// step when the owner decides.
const (
	AppName     = "Keluarga"
	AppIconFile = "icon.ico"
)

// Register wires the parental layer onto the chat core. Later tasks add the
// policy, the identity, the cards and the routes here.
func Register(mux *http.ServeMux, d app.Deps, core *chat.Core) {
	_, _, _ = mux, d, core
}
