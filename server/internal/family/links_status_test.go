package family

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/darktama/parentalcontrol/server/internal/devices"
	"github.com/darktama/parentalcontrol/server/internal/store"
)

func (lr *linkRig) deviceIDOf(cookie string) string {
	lr.t.Helper()
	var id string
	if err := lr.db.QueryRow(`SELECT device_id FROM devices WHERE key_hash=?`, store.Hash(cookie)).Scan(&id); err != nil {
		lr.t.Fatal(err)
	}
	return id
}

func (lr *linkRig) cardOf(deviceID string) (id int64, state string, p linkCardPayload) {
	lr.t.Helper()
	var raw string
	if err := lr.db.QueryRow(`SELECT id, state, payload FROM fam_card WHERE ref_kind='link' AND ref_id=?`, deviceID).Scan(&id, &state, &raw); err != nil {
		lr.t.Fatalf("card of %s: %v", deviceID, err)
	}
	_ = json.Unmarshal([]byte(raw), &p)
	return
}

func (lr *linkRig) linkStatus(cookie string) map[string]any {
	lr.t.Helper()
	w := lr.do(cred{device: cookie}, "GET", "/api/vps/link/status", "")
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		lr.t.Fatalf("link status: %d %s", w.Code, w.Body)
	}
	return out
}

// linkPhone redeems a fresh token and returns the device cookie.
func (lr *linkRig) linkPhone(name, ip string) string {
	tok, _ := lr.createToken(sidA, "Ayu")
	return deviceCookieValue(lr.redeem(fmt.Sprintf(`{"token":%q,"deviceName":%q}`, tok, name), name, ip))
}

func TestNewScanSupersedesOlderPendingCardAndDevice(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	lr.linkPhone("HP Lama", "10.0.0.1")
	scan2 := lr.now.Load()
	c2 := lr.linkPhone("HP Scan 2", "10.0.0.2")
	lr.now.Add(90)
	scan3 := lr.now.Load()
	c3 := lr.linkPhone("HP Scan 3", "10.0.0.3")

	id2, id3 := lr.deviceIDOf(c2), lr.deviceIDOf(c3)
	_, st2, p2 := lr.cardOf(id2)
	_, st3, p3 := lr.cardOf(id3)
	if st2 != "superseded" || p2.State != "superseded" {
		t.Fatalf("older card: state=%s payload.state=%s", st2, p2.State)
	}
	if st3 != "pending" || p3.State != "pending" {
		t.Fatalf("newer card: state=%s", st3)
	}
	if p2.LinkedAt != scan2 || p3.LinkedAt != scan3 {
		t.Fatalf("linkedAt %d/%d, want %d/%d", p2.LinkedAt, p3.LinkedAt, scan2, scan3)
	}
	// the chat message carries the final state too, so a reload shows no buttons
	var msgPayload string
	lr.db.QueryRow(`SELECT m.payload FROM chat_msg m JOIN fam_card c ON c.msg_id=m.id WHERE c.ref_id=?`, id2).Scan(&msgPayload)
	if !strings.Contains(msgPayload, `"state":"superseded"`) {
		t.Fatalf("message payload: %s", msgPayload)
	}
	if got := lr.linkStatus(c2)["status"]; got != "superseded" {
		t.Fatalf("older phone status: %v", got)
	}
	if got := lr.linkStatus(c3)["status"]; got != "pending" {
		t.Fatalf("newer phone status: %v", got)
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("superseded phone must not authenticate: %d", w.Code)
	}
	// deciding the superseded card is refused as already resolved
	id, _, _ := lr.cardOf(id2)
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", id), `{"action":"approve"}`); w.Code != 409 {
		t.Fatalf("decide on superseded card: %d", w.Code)
	}
}

func TestApprovingOneCardClosesTheOtherPendingCards(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	lr.linkPhone("HP Lama", "10.0.0.1")
	c2 := lr.linkPhone("HP Baru", "10.0.0.2")
	// A second pending row for the same child (as an older build could leave it).
	if _, err := lr.db.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, last_seen_at, kind)
		VALUES('stray', 'pc1', ?, ?, 'HP Nyasar', 'pending', ?, ?, 'phone')`, sidA, store.Hash("stray-key"), lr.now.Load(), lr.now.Load()); err != nil {
		t.Fatal(err)
	}
	devices.Default.OnPending(context.Background(), devices.PendingEvent{
		DeviceID: "stray", PCID: "pc1", ChildSid: sidA, ChildName: "Ayu", DeviceName: "HP Nyasar", CreatedAt: lr.now.Load(),
	})
	strayCard, st, _ := lr.cardOf("stray")
	if st != "pending" {
		t.Fatalf("stray card %s", st)
	}

	newCard, _, _ := lr.cardOf(lr.deviceIDOf(c2))
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", newCard), `{"action":"approve"}`); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if _, st, p := lr.cardOf("stray"); st != "superseded" || p.State != "superseded" {
		t.Fatalf("stray card after approve: %s", st)
	}
	var devSt string
	lr.db.QueryRow(`SELECT status FROM devices WHERE device_id='stray'`).Scan(&devSt)
	if devSt != "superseded" {
		t.Fatalf("stray device %s", devSt)
	}
	if n := lr.count(`SELECT COUNT(*) FROM fam_card WHERE kind='link' AND state='pending'`); n != 0 {
		t.Fatalf("%d link cards still pending", n)
	}
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", strayCard), `{"action":"approve"}`); w.Code != 409 {
		t.Fatalf("approving the closed card: %d", w.Code)
	}
}

func TestDeclineKeepsReasonOnDeviceAndCard(t *testing.T) {
	lr := newLinkRig(t, true)
	adm := cred{admin: lr.admin()}
	lr.children(sidA)
	lr.hello()

	lr.linkPhone("HP Lama", "10.0.0.1")
	c2 := lr.linkPhone("HP Baru", "10.0.0.2")
	card, _, _ := lr.cardOf(lr.deviceIDOf(c2))

	long := "  " + strings.Repeat("x", 300) + "  "
	body, _ := json.Marshal(map[string]string{"action": "decline", "reason": long})
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", card), string(body)); w.Code != 200 {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}
	st := lr.linkStatus(c2)
	if st["status"] != "declined" || st["reason"] != strings.Repeat("x", 200) {
		t.Fatalf("status after decline: %v", st)
	}
	_, cs, p := lr.cardOf(lr.deviceIDOf(c2))
	if cs != "declined" || p.DeclineReason != strings.Repeat("x", 200) {
		t.Fatalf("card: %s reason %d runes", cs, len([]rune(p.DeclineReason)))
	}
	if w := lr.do(cred{device: c2}, "GET", "/api/chat/me", ""); w.Code != 401 {
		t.Fatalf("declined phone must not authenticate: %d", w.Code)
	}

	// no reason: none is returned
	c3 := lr.linkPhone("HP Tiga", "10.0.0.3")
	card3, _, _ := lr.cardOf(lr.deviceIDOf(c3))
	if w := lr.do(adm, "POST", fmt.Sprintf("/api/fam/card/%d/decide", card3), `{"action":"decline"}`); w.Code != 200 {
		t.Fatalf("decline 2: %d", w.Code)
	}
	if st := lr.linkStatus(c3); st["status"] != "declined" || st["reason"] != nil {
		t.Fatalf("status without reason: %v", st)
	}
}
