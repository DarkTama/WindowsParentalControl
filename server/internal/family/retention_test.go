package family

import (
	"context"
	"testing"
	"time"
)

func TestRetentionPurgesFinalCardsAndExpiredAskDedupe(t *testing.T) {
	r, _, _, _ := ready(t)
	now := time.Unix(r.now.Load(), 0)
	old := now.AddDate(0, -4, 0).Unix()
	kidA := r.person(RoleChild, sidA)
	var directA int64
	r.db.QueryRow(`SELECT conv_id FROM chat_member WHERE person_id=? AND conv_id IN (SELECT id FROM chat_conv WHERE kind='direct')`, kidA).Scan(&directA)

	res1, err := r.db.Exec(`INSERT INTO chat_msg(conv_id, sender_id, kind, body, created_at) VALUES(?,?,?,?,?)`, directA, nil, "card", "", old)
	if err != nil {
		t.Fatal(err)
	}
	msgFinal, _ := res1.LastInsertId()

	res2, err := r.db.Exec(`INSERT INTO chat_msg(conv_id, sender_id, kind, body, created_at) VALUES(?,?,?,?,?)`, directA, nil, "card", "", old)
	if err != nil {
		t.Fatal(err)
	}
	msgOpen, _ := res2.LastInsertId()

	r.exec(`INSERT INTO fam_card(msg_id, child_person_id, kind, ref_kind, ref_id, state, payload, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		msgFinal, kidA, "extra_time", "grace", "g1", "approved", "{}", old, old)
	r.exec(`INSERT INTO fam_card(msg_id, child_person_id, kind, ref_kind, ref_id, state, payload, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		msgOpen, kidA, "extra_time", "grace", "g2", "pending", "{}", old, old)

	// Dedupe rows: one older than 48h, one newer than 48h.
	r.exec(`INSERT INTO fam_ask_dedupe(person_id, client_id, status, response, created_at) VALUES(?,?,?,?,?)`,
		kidA, "old-ask", 200, "{}", now.Add(-49*time.Hour).Unix())
	r.exec(`INSERT INTO fam_ask_dedupe(person_id, client_id, status, response, created_at) VALUES(?,?,?,?,?)`,
		kidA, "new-ask", 200, "{}", now.Add(-47*time.Hour).Unix())

	if _, err := r.core.RunRetention(context.Background(), now); err != nil {
		t.Fatal(err)
	}

	if n := r.count(`SELECT COUNT(*) FROM fam_card WHERE msg_id=?`, msgFinal); n != 0 {
		t.Fatal("finalized card row should be purged")
	}
	if n := r.count(`SELECT COUNT(*) FROM fam_card WHERE msg_id=?`, msgOpen); n != 1 {
		t.Fatal("non-final card row should not be purged")
	}
	if n := r.count(`SELECT COUNT(*) FROM fam_ask_dedupe WHERE client_id='old-ask'`); n != 0 {
		t.Fatal("expired fam_ask_dedupe row should be purged")
	}
	if n := r.count(`SELECT COUNT(*) FROM fam_ask_dedupe WHERE client_id='new-ask'`); n != 1 {
		t.Fatal("fresh fam_ask_dedupe row should remain")
	}

	// Second run with 0 messages purged still sweeps newly expired fam_ask_dedupe rows.
	later := now.Add(2 * time.Hour)
	if _, err := r.core.RunRetention(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT COUNT(*) FROM fam_ask_dedupe WHERE client_id='new-ask'`); n != 0 {
		t.Fatal("fam_ask_dedupe sweep should run even when 0 messages are purged")
	}
}
