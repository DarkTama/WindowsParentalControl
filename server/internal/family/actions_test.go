package family

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
)

func TestQuickActionsMapToAdminRoutesAndLeaveSystemLine(t *testing.T) {
	fr, adm, a, _ := readyFam(t)
	var seen []struct {
		path string
		body map[string]any
	}
	fr.tun.forwardFn = func(_ context.Context, r app.Req) (app.Res, error) {
		if r.Method == http.MethodGet && r.Path == "/api/admin/dashboard" {
			return app.Res{
				Status: 200,
				Body:   []byte(`{"children":[{"userId":7,"username":"Ayu","session":{"sessionId":3}}],"sessions":[{"sessionId":3,"userId":7,"username":"Ayu"}]}`),
			}, nil
		}
		var b map[string]any
		json.Unmarshal(r.Body, &b)
		seen = append(seen, struct {
			path string
			body map[string]any
		}{r.Path, b})
		return app.Res{Status: 200, Body: []byte(`{"success":true}`)}, nil
	}

	if w := fr.do(adm, "POST", "/api/fam/actions", fmt.Sprintf(`{"childSid":%q,"action":"grant","minutes":15}`, sidA)); w.Code != 200 {
		t.Fatalf("grant: %d %s", w.Code, w.Body)
	}
	if w := fr.do(adm, "POST", "/api/fam/actions", fmt.Sprintf(`{"childSid":%q,"action":"take","minutes":10}`, sidA)); w.Code != 200 {
		t.Fatalf("take: %d %s", w.Code, w.Body)
	}
	if w := fr.do(adm, "POST", "/api/fam/actions", fmt.Sprintf(`{"childSid":%q,"action":"lock"}`, sidA)); w.Code != 200 {
		t.Fatalf("lock: %d %s", w.Code, w.Body)
	}
	if w := fr.do(adm, "POST", "/api/fam/actions", fmt.Sprintf(`{"childSid":%q,"action":"message","text":"Ayo makan","urgent":true}`, sidA)); w.Code != 200 {
		t.Fatalf("message: %d %s", w.Code, w.Body)
	}

	if len(seen) != 4 {
		t.Fatalf("expected 4 action forwards, got %d", len(seen))
	}
	if seen[0].path != "/api/admin/grant" || int(seen[0].body["userId"].(float64)) != 7 || int(seen[0].body["minutes"].(float64)) != 15 {
		t.Fatalf("grant mismatch: %+v", seen[0])
	}
	if seen[1].path != "/api/admin/grant" || int(seen[1].body["userId"].(float64)) != 7 || int(seen[1].body["minutes"].(float64)) != -10 {
		t.Fatalf("take mismatch: %+v", seen[1])
	}
	if seen[2].path != "/api/admin/lock-session" || int(seen[2].body["sessionId"].(float64)) != 3 {
		t.Fatalf("lock mismatch: %+v", seen[2])
	}
	if seen[3].path != "/api/admin/prompt/send" || seen[3].body["username"] != "Ayu" || seen[3].body["message"] != "Ayo makan" || seen[3].body["urgency"] != "URGENT" {
		t.Fatalf("message mismatch: %+v", seen[3])
	}

	var directA int64
	fr.db.QueryRow(`SELECT conv_id FROM chat_member WHERE person_id=? AND conv_id IN (SELECT id FROM chat_conv WHERE kind='direct')`, fr.person(RoleChild, sidA)).Scan(&directA)
	wList := fr.do(a, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", directA), "")
	if wList.Code != 200 {
		t.Fatalf("list: %d", wList.Code)
	}
	body := wList.Body.String()
	for _, want := range []string{"+15 menit untuk Ayu", "-10 menit dari Ayu", "Layar Ayu dikunci", "Ayo makan"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing system line %q in %s", want, body)
		}
	}
	if n := fr.count(`SELECT COUNT(*) FROM chat_msg WHERE conv_id=? AND kind='system'`, directA); n != 4 {
		t.Fatalf("expected 4 system messages, got %d", n)
	}
}

func TestQuickActionsNeedAdminAndOnlinePC(t *testing.T) {
	fr, adm, a, _ := readyFam(t)
	wChild := fr.do(a, "POST", "/api/fam/actions", fmt.Sprintf(`{"childSid":%q,"action":"grant","minutes":15}`, sidA))
	if wChild.Code != http.StatusForbidden {
		t.Fatalf("child allowed quick action: %d", wChild.Code)
	}
	fr.tun.online.Store(false)
	wOff := fr.do(adm, "POST", "/api/fam/actions", fmt.Sprintf(`{"childSid":%q,"action":"grant","minutes":15}`, sidA))
	if wOff.Code != http.StatusServiceUnavailable || !strings.Contains(wOff.Body.String(), `"pc_offline"`) {
		t.Fatalf("expected 503 pc_offline, got %d %s", wOff.Code, wOff.Body)
	}
}

func TestSnapshotVisibilityPerRole(t *testing.T) {
	fr, adm, a, b := readyFam(t)
	args := SnapshotArgs{
		AsOf: fr.now.Load(),
		Children: []SnapshotChild{
			{Sid: sidA, Name: "Ayu", RemainingMin: 60, UsedMin: 30, TotalMin: 90, Active: true, LinkMode: "required"},
			{Sid: sidB, Name: "Budi", RemainingMin: 120, UsedMin: 0, TotalMin: 120, Active: false, LinkMode: "remind"},
		},
	}
	raw, _ := json.Marshal(args)
	if _, err := fr.svc.handleSnapshotOp(context.Background(), "pc1", raw); err != nil {
		t.Fatal(err)
	}

	// Child A sees only Ayu.
	wa := fr.do(a, "GET", "/api/fam/snapshot", "")
	if wa.Code != 200 || !strings.Contains(wa.Body.String(), sidA) || strings.Contains(wa.Body.String(), sidB) {
		t.Fatalf("child A snapshot leaked or missing: %d %s", wa.Code, wa.Body)
	}
	// Child B sees only Budi.
	wb := fr.do(b, "GET", "/api/fam/snapshot", "")
	if wb.Code != 200 || !strings.Contains(wb.Body.String(), sidB) || strings.Contains(wb.Body.String(), sidA) {
		t.Fatalf("child B snapshot leaked or missing: %d %s", wb.Code, wb.Body)
	}
	// Admin sees both.
	wadm := fr.do(adm, "GET", "/api/fam/snapshot", "")
	if wadm.Code != 200 || !strings.Contains(wadm.Body.String(), sidA) || !strings.Contains(wadm.Body.String(), sidB) {
		t.Fatalf("admin snapshot missing children: %d %s", wadm.Code, wadm.Body)
	}
	// WS broadcast to child A contains only child A.
	framesA := fr.hub.personFrames(fr.person(RoleChild, sidA))
	if len(framesA) != 1 {
		t.Fatalf("expected 1 WS snapshot for child A, got %d", len(framesA))
	}
	sf := framesA[0].(SnapshotFrame)
	if len(sf.Children) != 1 || sf.Children[0].Sid != sidA {
		t.Fatalf("WS snapshot leaked sibling: %+v", sf)
	}
}

func TestSnapshotAsOfLabelFieldAndPcOnline(t *testing.T) {
	fr, adm, _, _ := readyFam(t)
	// 10:05 UTC = 17:05 in WIB (+07:00)
	ts := time.Date(2026, 12, 12, 10, 5, 0, 0, time.UTC).Unix()
	raw, _ := json.Marshal(SnapshotArgs{
		AsOf:     ts,
		Children: []SnapshotChild{{Sid: sidA, Name: "Ayu", RemainingMin: 50, TotalMin: 120, LinkMode: "required"}},
	})
	if _, err := fr.svc.handleSnapshotOp(context.Background(), "pc1", raw); err != nil {
		t.Fatal(err)
	}
	w := fr.do(adm, "GET", "/api/fam/snapshot", "")
	var got struct {
		AsOf      int64  `json:"asOf"`
		AsOfLabel string `json:"asOfLabel"`
		PCOnline  bool   `json:"pcOnline"`
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if got.AsOf != ts || got.AsOfLabel != "per 17:05" || !got.PCOnline {
		t.Fatalf("unexpected snapshot meta: %+v", got)
	}
	fr.tun.online.Store(false)
	w2 := fr.do(adm, "GET", "/api/fam/snapshot", "")
	json.Unmarshal(w2.Body.Bytes(), &got)
	if got.PCOnline {
		t.Fatal("expected pcOnline=false when tunnel is offline")
	}
}

func TestUnreadNotifiesPCBestEffort(t *testing.T) {
	fr, adm, a, _ := readyFam(t)
	var directA int64
	fr.db.QueryRow(`SELECT conv_id FROM chat_member WHERE person_id=? AND conv_id IN (SELECT id FROM chat_conv WHERE kind='direct')`, fr.person(RoleChild, sidA)).Scan(&directA)

	// Admin sends a message -> child A's unread becomes 1, fam.unread notified.
	wSend := fr.do(adm, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"unread-msg-1","body":"halo ayu"}`, directA))
	if wSend.Code != 200 {
		t.Fatalf("send: %d %s", wSend.Code, wSend.Body)
	}
	var sent struct {
		Msg chat.MsgView `json:"msg"`
	}
	json.Unmarshal(wSend.Body.Bytes(), &sent)

	select {
	case u := <-fr.tun.notifyCh:
		if u.ChildSid != sidA || u.Count != 1 {
			t.Fatalf("expected unread 1 for %s, got %+v", sidA, u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fam.unread on message")
	}

	// Child A reads it -> unread becomes 0, fam.unread notified.
	if wRead := fr.do(a, "POST", "/api/chat/read", fmt.Sprintf(`{"conv":%d,"upTo":%d}`, directA, sent.Msg.ID)); wRead.Code != 200 {
		t.Fatalf("read: %d %s", wRead.Code, wRead.Body)
	}
	select {
	case u := <-fr.tun.notifyCh:
		if u.ChildSid != sidA || u.Count != 0 {
			t.Fatalf("expected unread 0 for %s, got %+v", sidA, u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fam.unread on read")
	}

	// PC offline -> send still succeeds without error/block.
	fr.tun.online.Store(false)
	if wSend2 := fr.do(adm, "POST", "/api/chat/msgs", fmt.Sprintf(`{"conv":%d,"clientId":"unread-msg-2","body":"offline"}`, directA)); wSend2.Code != 200 {
		t.Fatalf("send while PC off failed: %d", wSend2.Code)
	}
}
