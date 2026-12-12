package family

import (
	"net/http"
)

// requestsLimit caps the history the Waktu tab lists.
const requestsLimit = 50

// RequestView is one line of the request history: an ask card seen without the chat.
type RequestView struct {
	CardID    int64          `json:"cardId"`
	Kind      string         `json:"kind"`
	State     string         `json:"state"`
	ChildSid  string         `json:"childSid,omitempty"`
	ChildName string         `json:"childName,omitempty"`
	Payload   map[string]any `json:"payload"`
	CreatedAt int64          `json:"createdAt"`
	UpdatedAt int64          `json:"updatedAt"`
}

// handleRequests answers GET /api/fam/requests. It reads fam_card, so it works while the chat is
// switched off (the chat routes answer 403 then). A child gets their own asks, newest first,
// every state (an ask queued while the PC was off is "queued"). The admin gets what still waits
// for a decision, for every child. Link cards are not requests and are left out.
func (f *familyService) handleRequests(w http.ResponseWriter, r *http.Request) {
	p, ok := f.core.Who(w, r)
	if !ok {
		return
	}
	q := `SELECT c.id, c.kind, c.state, c.payload, c.created_at, c.updated_at, COALESCE(p.ref,''), COALESCE(p.display_name,'')
		FROM fam_card c JOIN chat_person p ON p.id=c.child_person_id
		WHERE c.kind<>'link' `
	var args []any
	switch p.Role {
	case RoleAdmin:
		q += `AND c.state IN ('queued','pending') `
	case RoleChild:
		q += `AND c.child_person_id=? `
		args = append(args, p.PersonID)
	default:
		writeFamErr(w, http.StatusForbidden, "forbidden")
		return
	}
	q += `ORDER BY c.created_at DESC, c.id DESC LIMIT ?`
	args = append(args, requestsLimit)
	rows, err := f.d.DB.QueryContext(r.Context(), q, args...)
	if err != nil {
		writeFamErr(w, http.StatusInternalServerError, "server")
		return
	}
	defer rows.Close()
	out := []RequestView{}
	for rows.Next() {
		var v RequestView
		var raw string
		if err := rows.Scan(&v.CardID, &v.Kind, &v.State, &raw, &v.CreatedAt, &v.UpdatedAt, &v.ChildSid, &v.ChildName); err != nil {
			writeFamErr(w, http.StatusInternalServerError, "server")
			return
		}
		v.Payload = storedCard{PayloadRaw: raw}.view().Payload
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		writeFamErr(w, http.StatusInternalServerError, "server")
		return
	}
	writeFamJSON(w, http.StatusOK, map[string]any{"requests": out})
}
