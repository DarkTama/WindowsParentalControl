package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

type retRig struct {
	t       *testing.T
	db      *store.DB
	core    *Core
	mux     *http.ServeMux
	now     atomic.Int64
	logBuf  *bytes.Buffer
	imgRoot string
	admin   Person
	kid1    Person
	kid2    Person
	group   int64
}

func newRetRig(t *testing.T, loc *time.Location) *retRig {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	rr := &retRig{t: t, db: db, logBuf: &buf}
	// Fixed reference time: 2026-06-15 10:00:00 UTC
	rr.now.Store(time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC).Unix())
	mux := http.NewServeMux()
	env := &Env{
		DB:       db,
		Log:      logger,
		Location: loc,
		Now:      func() time.Time { return time.Unix(rr.now.Load(), 0) },
		Authenticate: func(req *http.Request) (Principal, bool) {
			id, err := strconv.ParseInt(req.Header.Get("X-Person"), 10, 64)
			if err != nil {
				return Principal{}, false
			}
			var role string
			if db.QueryRow(`SELECT role FROM chat_person WHERE id=?`, id).Scan(&role) != nil {
				return Principal{}, false
			}
			return Principal{PersonID: id, Role: role, Method: "test"}, true
		},
	}
	rr.core = Register(mux, env)
	rr.mux = mux
	rr.imgRoot = filepath.Join(t.TempDir(), "img")
	rr.core.SetImageStorage(rr.imgRoot, fakeFS{total: 1000, free: 500})

	ctx := context.Background()
	rr.admin = mustPerson(t, rr.core, "admin", "", "Orang tua")
	rr.kid1 = mustPerson(t, rr.core, "member", "a", "Ayu")
	rr.kid2 = mustPerson(t, rr.core, "member", "b", "Budi")
	rr.group, _ = rr.core.EnsureGroup(ctx, "family", "", []int64{rr.admin.ID, rr.kid1.ID, rr.kid2.ID})
	return rr
}

func (r *retRig) do(as int64, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if as > 0 {
		req.Header.Set("X-Person", strconv.FormatInt(as, 10))
	}
	if method != "GET" {
		req.Header.Set("Origin", "http://"+req.Host)
	}
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req)
	return w
}

func (r *retRig) seedImage(id string, uploader int64, createdAt int64, attachedAt *int64) {
	r.t.Helper()
	s := r.core.images()
	j := jpegBytes(r.t, 8, 8)
	if err := s.store(id, "jpg", j, j); err != nil {
		r.t.Fatal(err)
	}
	var att any
	if attachedAt != nil {
		att = *attachedAt
	}
	_, err := r.db.Exec(`INSERT INTO chat_image(id, conv_id, uploader_id, mime, bytes, thumb_bytes, w, h, created_at, attached_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		id, r.group, uploader, "image/jpeg", len(j), len(j), 8, 8, createdAt, att)
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *retRig) seedMsg(sender int64, body, imgID string, replyTo int64, createdAt int64) int64 {
	r.t.Helper()
	var img, rep any
	if imgID != "" {
		img = imgID
	}
	if replyTo > 0 {
		rep = replyTo
	}
	res, err := r.db.Exec(`INSERT INTO chat_msg(conv_id, sender_id, kind, body, reply_to, image_id, created_at) VALUES(?,?,?,?,?,?,?)`,
		r.group, sender, "text", body, rep, img, createdAt)
	if err != nil {
		r.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func hexID(n int) string {
	return fmt.Sprintf("%032x", n)
}

func TestDeletesOldMessagesAndTheirFilesKeepsNew(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)
	cutoff := now.AddDate(0, -3, 0).Unix() // 2026-03-15 10:00:00 UTC

	oldImg := hexID(1)
	atOld := cutoff - 1
	r.seedImage(oldImg, r.kid1.ID, atOld, &atOld)
	oldMsg := r.seedMsg(r.kid1.ID, "old", oldImg, 0, atOld)

	eqImg := hexID(2)
	atEq := cutoff
	r.seedImage(eqImg, r.kid1.ID, atEq, &atEq)
	eqMsg := r.seedMsg(r.kid1.ID, "exact boundary", eqImg, 0, atEq)

	newImg := hexID(3)
	atNew := cutoff + 1
	r.seedImage(newImg, r.kid1.ID, atNew, &atNew)
	newMsg := r.seedMsg(r.kid1.ID, "new", newImg, 0, atNew)

	res, err := r.core.RunRetention(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if res.MessagesDeleted != 1 || res.ImagesDeleted != 1 || res.BytesFreed == 0 {
		t.Fatalf("unexpected result: %+v", res)
	}

	var cnt int
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_msg WHERE id=?`, oldMsg).Scan(&cnt)
	if cnt != 0 {
		t.Fatal("old message still exists")
	}
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_msg WHERE id IN (?,?)`, eqMsg, newMsg).Scan(&cnt)
	if cnt != 2 {
		t.Fatalf("boundary/new messages missing: %d", cnt)
	}

	s := r.core.images()
	for _, thumb := range []bool{false, true} {
		if _, err := os.Stat(s.path(oldImg, "jpg", thumb)); !os.IsNotExist(err) {
			t.Errorf("old image file (thumb=%v) still exists", thumb)
		}
		if _, err := os.Stat(s.path(eqImg, "jpg", thumb)); err != nil {
			t.Errorf("boundary image file (thumb=%v) missing: %v", thumb, err)
		}
		if _, err := os.Stat(s.path(newImg, "jpg", thumb)); err != nil {
			t.Errorf("new image file (thumb=%v) missing: %v", thumb, err)
		}
	}
}

func TestRunCanBeKilledHalfwayAndRerun(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)
	old := now.AddDate(0, -4, 0).Unix()

	const total = 750
	for i := 1; i <= total; i++ {
		img := ""
		if i%10 == 0 {
			img = hexID(i)
			r.seedImage(img, r.kid1.ID, old, &old)
		}
		r.seedMsg(r.kid1.ID, fmt.Sprintf("m%d", i), img, 0, old+int64(i))
	}

	ctx, cancel := context.WithCancel(context.Background())
	var batches int
	r.core.env.OnPurge = append(r.core.env.OnPurge, func(ids []int64) {
		batches++
		if batches == 1 {
			cancel()
		}
	})

	res1, err := r.core.RunRetention(ctx, now)
	if err == nil {
		t.Fatal("expected context canceled after batch 1")
	}
	if res1.MessagesDeleted != retentionBatchSize {
		t.Fatalf("deleted %d in batch 1, want %d", res1.MessagesDeleted, retentionBatchSize)
	}

	// Verify consistency: every remaining message with image_id has its chat_image row and files,
	// and no chat_image row exists without its message.
	var remainingMsgs, remainingImgs, orphanAttached int
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_msg`).Scan(&remainingMsgs)
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_image`).Scan(&remainingImgs)
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_image WHERE NOT EXISTS (SELECT 1 FROM chat_msg WHERE chat_msg.image_id = chat_image.id)`).Scan(&orphanAttached)
	if remainingMsgs != total-retentionBatchSize || remainingImgs != 25 || orphanAttached != 0 {
		t.Fatalf("halfway state: msgs=%d imgs=%d orphanAttached=%d", remainingMsgs, remainingImgs, orphanAttached)
	}
	rows, _ := r.db.Query(`SELECT image_id FROM chat_msg WHERE image_id IS NOT NULL`)
	s := r.core.images()
	for rows.Next() {
		var id string
		rows.Scan(&id)
		if _, err := os.Stat(s.path(id, "jpg", false)); err != nil {
			t.Fatalf("remaining message missing file %s: %v", id, err)
		}
	}
	rows.Close()

	// Rerun finishes the remaining 250 messages and 25 images.
	res2, err := r.core.RunRetention(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if res2.MessagesDeleted != total-retentionBatchSize || res2.ImagesDeleted != 25 {
		t.Fatalf("rerun result: %+v", res2)
	}
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_msg`).Scan(&remainingMsgs)
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_image`).Scan(&remainingImgs)
	if remainingMsgs != 0 || remainingImgs != 0 {
		t.Fatalf("after rerun: msgs=%d imgs=%d", remainingMsgs, remainingImgs)
	}
}

func TestNeverTouchesPersonsDevicesPasskeys(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)
	old := now.AddDate(0, -6, 0).Unix()

	r.db.Exec(`INSERT INTO admin_user(id, user_handle, created_at) VALUES(1, x'01', 1)`)
	r.db.Exec(`INSERT INTO passkeys(credential_id, name, credential, created_at, person_id) VALUES(x'02', 'key', x'03', 1, ?)`, r.admin.ID)
	r.db.Exec(`INSERT INTO pcs(pc_id, name, secret_hash, created_at) VALUES('pc1', 'Home', 'hash', 1)`)
	r.db.Exec(`INSERT INTO devices(device_id, pc_id, child_sid, key_hash, name, status, created_at, person_id) VALUES('d1', 'pc1', 'S-1', 'kh', 'Phone', 'active', 1, ?)`, r.kid1.ID)
	r.db.Exec(`INSERT INTO chat_person_pref(person_id, quiet_from, quiet_to) VALUES(?, '21:00', '06:00')`, r.kid1.ID)
	r.db.Exec(`INSERT INTO server_kv(k, v) VALUES('vapid_public', 'pub')`)
	r.db.Exec(`INSERT INTO chat_push(person_id, credential_id, endpoint, p256dh, auth, created_at, failures) VALUES(?,?,?,?,?,?,?)`,
		r.kid1.ID, "d1", "https://fcm.googleapis.com/bad", "p", "a", old, 5)
	r.db.Exec(`INSERT INTO chat_push(person_id, credential_id, endpoint, p256dh, auth, created_at, failures) VALUES(?,?,?,?,?,?,?)`,
		r.kid1.ID, "d1", "https://fcm.googleapis.com/ok", "p", "a", old, 4)
	r.seedMsg(r.kid1.ID, "old", "", 0, old)

	res, err := r.core.RunRetention(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if res.MessagesDeleted != 1 || res.PushDeleted != 1 {
		t.Fatalf("unexpected counts: %+v", res)
	}

	checks := map[string]int{
		`SELECT COUNT(*) FROM chat_person`:                                       3,
		`SELECT COUNT(*) FROM devices`:                                           1,
		`SELECT COUNT(*) FROM passkeys`:                                          1,
		`SELECT COUNT(*) FROM chat_conv`:                                         1,
		`SELECT COUNT(*) FROM chat_member`:                                       3,
		`SELECT COUNT(*) FROM chat_person_pref`:                                  1,
		`SELECT COUNT(*) FROM server_kv WHERE k='vapid_public'`:                  1,
		`SELECT COUNT(*) FROM chat_push`:                                         1,
		`SELECT COUNT(*) FROM chat_push WHERE endpoint LIKE '%/ok'`:              1,
		`SELECT COUNT(*) FROM audit WHERE action='chat.retention'`:               1,
	}
	for q, want := range checks {
		var got int
		if err := r.db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Errorf("%s: got %d (err %v), want %d", q, got, err, want)
		}
	}
}

func TestReplyToPurgedMessageStillRenders(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)
	old := now.AddDate(0, -4, 0).Unix()

	m1 := r.seedMsg(r.kid1.ID, "purged soon", "", 0, old)
	m2 := r.seedMsg(r.kid2.ID, "replying to old", "", m1, now.Unix()-60)

	if _, err := r.core.RunRetention(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	w := r.do(r.kid1.ID, "GET", fmt.Sprintf("/api/chat/msgs?conv=%d", r.group), "")
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	var out struct {
		Msgs []MsgView `json:"msgs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Msgs) != 1 || out.Msgs[0].ID != m2 || out.Msgs[0].ReplyTo != m1 {
		t.Fatalf("unexpected msgs: %+v", out.Msgs)
	}
}

func TestOnPurgeHookReceivesIDs(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)
	old := now.AddDate(0, -4, 0).Unix()

	m1 := r.seedMsg(r.kid1.ID, "a", "", 0, old)
	m2 := r.seedMsg(r.kid1.ID, "b", "", 0, old+1)
	_ = r.seedMsg(r.kid1.ID, "keep", "", 0, now.Unix())

	var got []int64
	r.core.env.OnPurge = append(r.core.env.OnPurge, func(ids []int64) {
		got = append(got, ids...)
	})
	if _, err := r.core.RunRetention(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != m1 || got[1] != m2 {
		t.Fatalf("OnPurge got %v, want [%d %d]", got, m1, m2)
	}

	// Second run with nothing to purge does not invoke OnPurge.
	got = nil
	if _, err := r.core.RunRetention(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no OnPurge call when 0 purged, got %v", got)
	}
}

func TestOrphanImagesRemovedAfterOneHour(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)

	oldOrphan := hexID(10)
	freshOrphan := hexID(11)
	r.seedImage(oldOrphan, r.kid1.ID, now.Add(-61*time.Minute).Unix(), nil)
	r.seedImage(freshOrphan, r.kid1.ID, now.Add(-59*time.Minute).Unix(), nil)

	res, err := r.core.RunRetention(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if res.OrphansDeleted != 1 {
		t.Fatalf("orphans deleted=%d, want 1", res.OrphansDeleted)
	}
	s := r.core.images()
	if _, err := os.Stat(s.path(oldOrphan, "jpg", false)); !os.IsNotExist(err) {
		t.Error("old orphan file still on disk")
	}
	if _, err := os.Stat(s.path(freshOrphan, "jpg", false)); err != nil {
		t.Errorf("fresh orphan file removed prematurely: %v", err)
	}
	var cnt int
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_image`).Scan(&cnt)
	if cnt != 1 {
		t.Fatalf("chat_image count=%d, want 1", cnt)
	}
}

func TestSweepRemovesUnreferencedFilesOnly(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)
	att := now.Unix()

	valid := hexID(20)
	r.seedImage(valid, r.kid1.ID, att, &att)
	r.seedMsg(r.kid1.ID, "", valid, 0, att)

	s := r.core.images()
	unrefMain := s.path(hexID(21), "jpg", false)
	unrefThumb := s.path(hexID(21), "jpg", true)
	wrongExt := s.path(valid, "webp", false)
	os.MkdirAll(filepath.Dir(unrefMain), 0o700)
	os.WriteFile(unrefMain, []byte("stray"), 0o600)
	os.WriteFile(unrefThumb, []byte("stray-t"), 0o600)
	os.WriteFile(wrongExt, []byte("wrong-ext"), 0o600)

	staleTmp := filepath.Join(s.root, ".up-stale")
	os.WriteFile(staleTmp, []byte("tmp"), 0o600)
	oldWall := time.Now().Add(-2 * time.Hour)
	os.Chtimes(staleTmp, oldWall, oldWall)

	freshTmp := filepath.Join(s.root, ".up-fresh")
	os.WriteFile(freshTmp, []byte("tmp"), 0o600)

	res, err := r.core.RunRetention(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if res.SweptFiles != 4 {
		t.Fatalf("swept=%d, want 4", res.SweptFiles)
	}
	if _, err := os.Stat(s.path(valid, "jpg", false)); err != nil {
		t.Errorf("valid image removed: %v", err)
	}
	if _, err := os.Stat(s.path(valid, "jpg", true)); err != nil {
		t.Errorf("valid thumb removed: %v", err)
	}
	for _, gone := range []string{unrefMain, unrefThumb, wrongExt, staleTmp} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should have been swept", gone)
		}
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Errorf("fresh temp file should not be swept: %v", err)
	}
}

func TestPreviewCountsWithoutDeleting(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)

	t2m := now.AddDate(0, -2, 0).Unix()
	t4m := now.AddDate(0, -4, 0).Unix()
	t7m := now.AddDate(0, -7, 0).Unix()

	img2 := hexID(30)
	img4 := hexID(31)
	img7 := hexID(32)
	r.seedImage(img2, r.kid1.ID, t2m, &t2m)
	r.seedImage(img4, r.kid1.ID, t4m, &t4m)
	r.seedImage(img7, r.kid1.ID, t7m, &t7m)

	r.seedMsg(r.kid1.ID, "2m", img2, 0, t2m)
	r.seedMsg(r.kid1.ID, "4m-1", img4, 0, t4m)
	r.seedMsg(r.kid1.ID, "4m-2", "", 0, t4m+1)
	r.seedMsg(r.kid1.ID, "7m", img7, 0, t7m)

	w := r.do(r.admin.ID, "GET", "/api/chat/admin/retention/preview?months=3", "")
	if w.Code != 200 {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	var p Preview
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Months != 3 || p.Messages != 3 || p.Images != 2 {
		t.Fatalf("preview 3m: %+v, want {Months:3 Messages:3 Images:2}", p)
	}

	// Verify nothing was deleted.
	var msgs, imgs int
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_msg`).Scan(&msgs)
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_image`).Scan(&imgs)
	if msgs != 4 || imgs != 3 {
		t.Fatalf("preview modified counts: msgs=%d imgs=%d", msgs, imgs)
	}

	// Invalid months rejected, non-admin refused.
	if w := r.do(r.admin.ID, "GET", "/api/chat/admin/retention/preview?months=4", ""); w.Code != 400 {
		t.Fatalf("4 months: %d", w.Code)
	}
	if w := r.do(r.kid1.ID, "GET", "/api/chat/admin/retention/preview?months=3", ""); w.Code != 403 {
		t.Fatalf("non-admin: %d", w.Code)
	}
}

func TestOnlyAdminCanChangeSettingsAndAllowedValuesOnly(t *testing.T) {
	r := newRetRig(t, time.UTC)

	routes := [][3]string{
		{"GET", "/api/chat/admin/settings", ""},
		{"POST", "/api/chat/admin/settings", `{"retentionMonths":6}`},
		{"GET", "/api/chat/admin/retention/preview?months=3", ""},
		{"GET", "/api/chat/admin/storage", ""},
		{"POST", "/api/chat/admin/retention/run", ""},
	}
	for _, rt := range routes {
		if w := r.do(r.kid1.ID, rt[0], rt[1], rt[2]); w.Code != 403 {
			t.Errorf("non-admin %s %s: %d, want 403", rt[0], rt[1], w.Code)
		}
		if w := r.do(0, rt[0], rt[1], rt[2]); w.Code != 401 {
			t.Errorf("anon %s %s: %d, want 401", rt[0], rt[1], w.Code)
		}
	}

	// Disallowed retentionMonths.
	for _, bad := range []int{0, -1, 4, 5, 24} {
		w := r.do(r.admin.ID, "POST", "/api/chat/admin/settings", fmt.Sprintf(`{"retentionMonths":%d}`, bad))
		if w.Code != 400 {
			t.Errorf("retentionMonths=%d: %d, want 400", bad, w.Code)
		}
	}

	// Valid update of retentionMonths, adminName, and quietDefaults.
	body := fmt.Sprintf(`{"retentionMonths":6,"adminName":"Papa & Mama","quietDefaults":[{"personId":%d,"from":"21:00","to":"06:00"}]}`, r.kid1.ID)
	w := r.do(r.admin.ID, "POST", "/api/chat/admin/settings", body)
	if w.Code != 200 {
		t.Fatalf("post settings: %d %s", w.Code, w.Body)
	}
	var got adminSettingsResp
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.RetentionMonths != 6 || got.AdminName != "Papa & Mama" {
		t.Fatalf("got %+v", got)
	}
	var found bool
	for _, q := range got.QuietDefaults {
		if q.PersonID == r.kid1.ID && q.From == "21:00" && q.To == "06:00" {
			found = true
		}
	}
	if !found {
		t.Fatalf("quietDefaults not persisted: %+v", got.QuietDefaults)
	}

	// Bad quiet hours or blank admin name.
	if w := r.do(r.admin.ID, "POST", "/api/chat/admin/settings", `{"adminName":"   "}`); w.Code != 400 {
		t.Fatalf("blank adminName: %d", w.Code)
	}
	if w := r.do(r.admin.ID, "POST", "/api/chat/admin/settings", fmt.Sprintf(`{"quietDefaults":[{"personId":%d,"from":"25:00","to":"06:00"}]}`, r.kid1.ID)); w.Code != 400 {
		t.Fatalf("bad quiet hours: %d", w.Code)
	}

	// Manual run endpoint executes retention.
	old := time.Unix(r.now.Load(), 0).AddDate(0, -7, 0).Unix()
	r.seedMsg(r.kid1.ID, "very old", "", 0, old)
	w = r.do(r.admin.ID, "POST", "/api/chat/admin/retention/run", "")
	if w.Code != 200 {
		t.Fatalf("run endpoint: %d %s", w.Code, w.Body)
	}
	var res Result
	json.Unmarshal(w.Body.Bytes(), &res)
	if res.MessagesDeleted != 1 {
		t.Fatalf("manual run result: %+v", res)
	}
}

func TestSchedulerRunsAtConfiguredTimeOnce(t *testing.T) {
	loc := time.FixedZone("WIB", 7*3600)
	r := newRetRig(t, loc)
	// 2026-06-15 03:39:00 WIB
	cur := time.Date(2026, 6, 15, 3, 39, 0, 0, loc)
	r.now.Store(cur.Unix())

	old := cur.AddDate(0, -4, 0).Unix()
	r.seedMsg(r.kid1.ID, "scheduled purge", "", 0, old)

	if _, err := ParseRetentionTime(func(string) string { return "25:00" }); err == nil {
		t.Fatal("expected invalid PCS_RETENTION_TIME error")
	}
	hhmm, err := ParseRetentionTime(func(k string) string {
		if k == "PCS_RETENTION_TIME" {
			return "03:40"
		}
		return ""
	})
	if err != nil || hhmm != "03:40" {
		t.Fatalf("ParseRetentionTime: %q %v", hhmm, err)
	}

	waits := make(chan time.Duration, 4)
	ticks := make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.core.runRetentionLoop(ctx, hhmm, func(d time.Duration) (<-chan time.Time, func()) {
			waits <- d
			return ticks, func() {}
		})
	}()

	if w := <-waits; w != time.Minute {
		t.Fatalf("first wait=%v, want 1m", w)
	}
	// Advance clock to 03:40:00 and trigger the timer once.
	cur = cur.Add(time.Minute)
	r.now.Store(cur.Unix())
	ticks <- cur

	// Next wait must be ~24h (scheduled for tomorrow, not running twice today).
	if w := <-waits; w != 24*time.Hour {
		t.Fatalf("second wait=%v, want 24h", w)
	}

	var cnt int
	r.db.QueryRow(`SELECT COUNT(*) FROM chat_msg`).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("scheduled retention did not run: %d msgs left", cnt)
	}
	var runs int
	r.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action='chat.retention'`).Scan(&runs)
	if runs != 1 {
		t.Fatalf("audit rows=%d, want 1", runs)
	}

	cancel()
	<-done
}

func TestStorageEndpointShapeAndLowDiskLevels(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0).Unix()
	img := hexID(40)
	r.seedImage(img, r.kid1.ID, now, &now)
	r.seedMsg(r.kid1.ID, "hi", img, 0, now)

	cases := []struct {
		name      string
		free      uint64
		wantLevel string
		wantAmber bool
		wantRed   bool
	}{
		{"ok 50%", 500, "ok", false, false},
		{"ok 20%", 200, "ok", false, false},
		{"amber 19%", 190, "amber", true, false},
		{"amber 10%", 100, "amber", true, false},
		{"red 9%", 90, "red", false, true},
	}
	for _, tc := range cases {
		r.core.SetImageStorage("", fakeFS{total: 1000, free: tc.free})
		w := r.do(r.admin.ID, "GET", "/api/chat/admin/storage", "")
		if w.Code != 200 {
			t.Fatalf("%s: status %d %s", tc.name, w.Code, w.Body)
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"diskTotal", "diskFree", "freePercent", "level", "amber", "red", "chatImageBytes", "dbBytes", "imageCount", "messageCount", "oldest", "nextRunAt"} {
			if _, ok := body[k]; !ok {
				t.Errorf("%s: missing key %q in %v", tc.name, k, body)
			}
		}
		if body["level"] != tc.wantLevel || body["amber"] != tc.wantAmber || body["red"] != tc.wantRed {
			t.Errorf("%s: got level=%v amber=%v red=%v", tc.name, body["level"], body["amber"], body["red"])
		}
		if body["nextRunAt"].(float64) <= float64(now) {
			t.Errorf("%s: nextRunAt=%v not in future", tc.name, body["nextRunAt"])
		}
	}
}

func TestRetentionLogsCountsNotContent(t *testing.T) {
	r := newRetRig(t, time.UTC)
	now := time.Unix(r.now.Load(), 0)
	old := now.AddDate(0, -4, 0).Unix()

	secretBody := "super-secret-child-message-body"
	secretImg := hexID(99)
	r.seedImage(secretImg, r.kid1.ID, old, &old)
	r.seedMsg(r.kid1.ID, secretBody, secretImg, 0, old)

	if _, err := r.core.RunRetention(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	logged := r.logBuf.String()
	if !strings.Contains(logged, `"msgs":1`) || !strings.Contains(logged, `"imgs":1`) || !strings.Contains(logged, `"bytesFreed":`) {
		t.Fatalf("missing counts in slog output: %s", logged)
	}
	if strings.Contains(logged, secretBody) || strings.Contains(logged, secretImg) {
		t.Fatalf("slog output leaked content: %s", logged)
	}

	var detail string
	r.db.QueryRow(`SELECT detail FROM audit WHERE action='chat.retention'`).Scan(&detail)
	if strings.Contains(detail, secretBody) || strings.Contains(detail, secretImg) {
		t.Fatalf("audit leaked content: %s", detail)
	}
	if !strings.Contains(detail, "msgs=1") || !strings.Contains(detail, "bytes=") {
		t.Fatalf("audit missing counts: %s", detail)
	}
}
