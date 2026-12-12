package chat

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/store"
)

type fakeFS struct{ total, free uint64 }

func (f fakeFS) Statfs(string) (uint64, uint64, error) { return f.total, f.free, nil }

type imgEnv struct {
	t      *testing.T
	c      *Core
	srv    *httptest.Server
	now    *time.Time
	admin  Person
	kid1   Person
	kid2   Person
	group  int64
	direct map[int64]int64 // kid id -> direct conv
	root   string
}

func newImgEnv(t *testing.T, mut func(*Limits)) *imgEnv {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := time.Unix(1_800_000_000, 0)
	lim := DefaultLimits()
	if mut != nil {
		mut(&lim)
	}
	e := &imgEnv{t: t, now: &now, direct: map[int64]int64{}}
	env := &Env{DB: db, Limits: lim, Now: func() time.Time { return now }}
	env.Authenticate = func(r *http.Request) (Principal, bool) {
		id, err := strconv.ParseInt(r.Header.Get("X-Person"), 10, 64)
		if err != nil {
			return Principal{}, false
		}
		var role string
		if db.QueryRow(`SELECT role FROM chat_person WHERE id=?`, id).Scan(&role) != nil {
			return Principal{}, false
		}
		return Principal{PersonID: id, Role: role}, true
	}
	mux := http.NewServeMux()
	e.c = Register(mux, env)
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	e.root = filepath.Join(t.TempDir(), "img")
	e.c.SetImageStorage(e.root, fakeFS{total: 100, free: 50})
	ctx := context.Background()
	e.admin = mustPerson(t, e.c, "admin", "", "Admin")
	e.kid1 = mustPerson(t, e.c, "kid", "a", "Kid A")
	e.kid2 = mustPerson(t, e.c, "kid", "b", "Kid B")
	e.group, _ = e.c.EnsureGroup(ctx, "family", "", []int64{e.admin.ID, e.kid1.ID, e.kid2.ID})
	e.direct[e.kid1.ID], _ = e.c.EnsureDirect(ctx, e.admin.ID, e.kid1.ID)
	e.direct[e.kid2.ID], _ = e.c.EnsureDirect(ctx, e.admin.ID, e.kid2.ID)
	return e
}

func jpegBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withExif inserts an APP1 segment (with fake GPS text) and a comment after SOI.
func withExif(b []byte) []byte {
	app1 := append([]byte("Exif\x00\x00GPSLatitude=51.5"), 0)
	com := []byte("secret comment")
	seg := func(marker byte, data []byte) []byte {
		out := []byte{0xFF, marker, 0, 0}
		binary.BigEndian.PutUint16(out[2:], uint16(len(data)+2))
		return append(out, data...)
	}
	out := append([]byte{}, b[:2]...)
	out = append(out, seg(0xE1, app1)...)
	out = append(out, seg(0xFE, com)...)
	return append(out, b[2:]...)
}

func riff(chunks ...[]byte) []byte {
	body := []byte("WEBP")
	for _, c := range chunks {
		body = append(body, c...)
	}
	out := []byte("RIFF\x00\x00\x00\x00")
	binary.LittleEndian.PutUint32(out[4:], uint32(len(body)))
	return append(out, body...)
}

func chunk(tag string, data []byte) []byte {
	out := []byte(tag + "\x00\x00\x00\x00")
	binary.LittleEndian.PutUint32(out[4:], uint32(len(data)))
	out = append(out, data...)
	if len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

// vp8l is a lossless header for w x h followed by pad bytes of fake data. It
// is enough for header-only decoding, which is all the server does.
func vp8l(w, h, pad int) []byte {
	v := uint32(w-1) | uint32(h-1)<<14
	d := []byte{0x2f, byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
	return chunk("VP8L", append(d, make([]byte, pad)...))
}

func webpBytes(w, h, pad int) []byte { return riff(vp8l(w, h, pad)) }

func webpWithExif(w, h int) []byte {
	vp8x := make([]byte, 10)
	vp8x[0] = 0x08 | 0x04
	vp8x[4], vp8x[5], vp8x[6] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
	vp8x[7], vp8x[8], vp8x[9] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
	return riff(chunk("VP8X", vp8x), chunk("EXIF", []byte("GPSLatitude=51.5")), chunk("XMP ", []byte("<x:xmpmeta/>")), vp8l(w, h, 20))
}

type form struct {
	file, thumb []byte
	conv        int64
	clientID    string
	person      int64
}

func (e *imgEnv) post(f form) (int, map[string]any) {
	e.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if f.file != nil {
		fw, _ := mw.CreateFormFile("file", "photo.webp")
		fw.Write(f.file)
	}
	if f.thumb != nil {
		fw, _ := mw.CreateFormFile("thumb", "t.webp")
		fw.Write(f.thumb)
	}
	mw.WriteField("conv", strconv.FormatInt(f.conv, 10))
	if f.clientID != "" {
		mw.WriteField("clientId", f.clientID)
	}
	mw.Close()
	return e.do(f.person, mw.FormDataContentType(), &body)
}

func (e *imgEnv) do(person int64, ctype string, body io.Reader) (int, map[string]any) {
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/chat/images", body)
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("X-Person", strconv.FormatInt(person, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func (e *imgEnv) get(person int64, path string) (*http.Response, []byte) {
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.Header.Set("X-Person", strconv.FormatInt(person, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (e *imgEnv) upload(person, conv int64, file []byte) string {
	e.t.Helper()
	st, m := e.post(form{file: file, thumb: file, conv: conv, person: person})
	if st != 200 {
		e.t.Fatalf("upload: %d %v", st, m)
	}
	return m["imageId"].(string)
}

func TestUploadAcceptsWebPAndJPEGWithinLimits(t *testing.T) {
	e := newImgEnv(t, nil)
	for name, b := range map[string][]byte{"jpeg": jpegBytes(t, 64, 48), "webp": webpBytes(64, 48, 100)} {
		st, m := e.post(form{file: b, thumb: b, conv: e.direct[e.kid1.ID], person: e.kid1.ID})
		if st != 200 || m["w"] != float64(64) || m["h"] != float64(48) || len(m["imageId"].(string)) != 32 {
			t.Fatalf("%s: %d %v", name, st, m)
		}
	}
}

func TestUploadRejectsSVGPNGGIFAndRenamedFiles(t *testing.T) {
	e := newImgEnv(t, nil)
	var pngB bytes.Buffer
	png.Encode(&pngB, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	cases := map[string][]byte{
		"png named webp": pngB.Bytes(),
		"svg":            []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"gif":            []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		"html as jpeg":   []byte("<html>FF D8 FF</html>"),
	}
	for name, b := range cases {
		if st, m := e.post(form{file: b, conv: e.group, person: e.kid1.ID}); st != 415 || m["code"] != "unsupported_type" {
			t.Errorf("%s: status %d %v, want 415 unsupported_type", name, st, m)
		}
	}
}

func TestUploadRejectsOversizeAndHugeDimensions(t *testing.T) {
	e := newImgEnv(t, nil)
	big := webpBytes(100, 100, int(e.c.env.Limits.ImageMaxBytes)) // header ok, > 1.5 MiB
	if st, _ := e.post(form{file: big, conv: e.group, person: e.kid1.ID}); st != 413 {
		t.Errorf("oversize: %d", st)
	}
	if st, _ := e.post(form{file: webpBytes(2049, 10, 10), conv: e.group, person: e.kid1.ID}); st != 422 {
		t.Errorf("2049 px: %d", st)
	}
	// A JPEG whose header claims 60000 x 60000 pixels: refused from the header.
	j := jpegBytes(t, 16, 16)
	i := bytes.Index(j, []byte{0xFF, 0xC0})
	binary.BigEndian.PutUint16(j[i+5:], 60000)
	binary.BigEndian.PutUint16(j[i+7:], 60000)
	if st, _ := e.post(form{file: j, conv: e.group, person: e.kid1.ID}); st != 422 {
		t.Errorf("bomb header: %d", st)
	}
}

func TestMetadataIsStripped(t *testing.T) {
	e := newImgEnv(t, nil)
	jb := withExif(jpegBytes(t, 32, 32))
	if !bytes.Contains(jb, []byte("GPSLatitude")) {
		t.Fatal("fixture has no EXIF")
	}
	jid := e.upload(e.kid1.ID, e.group, jb)
	wid := e.upload(e.kid1.ID, e.group, webpWithExif(32, 32))
	s := e.c.images()
	for _, c := range []struct{ id, ext string }{{jid, "jpg"}, {wid, "webp"}} {
		for _, thumb := range []bool{false, true} {
			b, err := os.ReadFile(s.path(c.id, c.ext, thumb))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(b, []byte("GPSLatitude")) || bytes.Contains(b, []byte("secret comment")) || bytes.Contains(b, []byte("xmpmeta")) {
				t.Errorf("%s still has metadata", c.ext)
			}
			if _, err := decodeConfig(sniffImage(b), b); err != nil {
				t.Errorf("%s no longer decodes: %v", c.ext, err)
			}
		}
	}
	// The cleaned WebP is a consistent RIFF file with the metadata flags cleared.
	b, _ := os.ReadFile(s.path(wid, "webp", false))
	if int(binary.LittleEndian.Uint32(b[4:8]))+8 != len(b) {
		t.Error("RIFF size not fixed up")
	}
	if b[12+8]&0x0C != 0 {
		t.Error("VP8X still flags EXIF/XMP")
	}
}

func TestTruncatedWebPRejected(t *testing.T) {
	e := newImgEnv(t, nil)
	b := webpBytes(64, 64, 400)
	if st, _ := e.post(form{file: b[:len(b)-100], conv: e.group, person: e.kid1.ID}); st != 422 {
		t.Errorf("truncated RIFF: %d", st)
	}
	j := jpegBytes(t, 64, 64)
	if st, _ := e.post(form{file: j[:len(j)-50], conv: e.group, person: e.kid1.ID}); st != 422 {
		t.Errorf("truncated JPEG: %d", st)
	}
}

func TestServeNeedsMembership(t *testing.T) {
	e := newImgEnv(t, nil)
	id := e.upload(e.kid1.ID, e.direct[e.kid1.ID], jpegBytes(t, 32, 32))
	if err := e.c.AttachImage(context.Background(), id, e.direct[e.kid1.ID], e.kid1.ID); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.get(e.kid2.ID, "/api/chat/img/"+id); r.StatusCode != 404 {
		t.Errorf("sibling: %d", r.StatusCode)
	}
	r, b := e.get(e.admin.ID, "/api/chat/img/"+id)
	if r.StatusCode != 200 || len(b) == 0 {
		t.Fatalf("member: %d", r.StatusCode)
	}
	h := r.Header
	if h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Cache-Control"), "immutable") || !strings.Contains(h.Get("Cache-Control"), "private") ||
		!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("headers: %v", h)
	}
	if r, tb := e.get(e.kid1.ID, "/api/chat/img/"+id+"?t=1"); r.StatusCode != 200 || len(tb) == 0 {
		t.Errorf("thumb: %d", r.StatusCode)
	}
}

func TestServeUnknownOrMalformedIdIs404(t *testing.T) {
	e := newImgEnv(t, nil)
	id := e.upload(e.kid1.ID, e.group, jpegBytes(t, 8, 8))
	for _, p := range []string{"..%2Fx", "abc", strings.ToUpper(id), id + "0", strings.Repeat("0", 32)} {
		r, b := e.get(e.kid1.ID, "/api/chat/img/"+p)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if r.StatusCode != 404 || m["code"] != "not_found" {
			t.Errorf("%q: %d %v", p, r.StatusCode, m)
		}
	}
}

func TestOrphanImageIsNotServedToOthers(t *testing.T) {
	e := newImgEnv(t, nil)
	id := e.upload(e.kid1.ID, e.group, jpegBytes(t, 8, 8)) // never attached
	if r, _ := e.get(e.kid1.ID, "/api/chat/img/"+id); r.StatusCode != 200 {
		t.Errorf("uploader: %d", r.StatusCode)
	}
	for _, p := range []int64{e.kid2.ID, e.admin.ID} {
		if r, _ := e.get(p, "/api/chat/img/"+id); r.StatusCode != 404 {
			t.Errorf("person %d: %d", p, r.StatusCode)
		}
	}
}

func TestUploadNeedsMembershipOfTheConversation(t *testing.T) {
	e := newImgEnv(t, nil)
	if st, _ := e.post(form{file: jpegBytes(t, 8, 8), conv: e.direct[e.kid2.ID], person: e.kid1.ID}); st != 403 {
		t.Errorf("sibling's direct chat: %d", st)
	}
	if st, m := e.post(form{file: jpegBytes(t, 8, 8), conv: e.group, person: 0}); st != 401 || m["code"] != "unauthorized" {
		t.Errorf("anonymous: %d %v", st, m)
	}
}

func TestPerSenderDailyAndHourlyLimits(t *testing.T) {
	e := newImgEnv(t, func(l *Limits) { l.ImagesPerHour = 2; l.ImagesPerDay = 3; l.AdminImagesPerDay = 4 })
	j := jpegBytes(t, 8, 8)
	for i := 0; i < 2; i++ {
		e.upload(e.kid1.ID, e.group, j)
	}
	if st, _ := e.post(form{file: j, conv: e.group, person: e.kid1.ID}); st != 429 {
		t.Errorf("hourly: %d", st)
	}
	if st, _ := e.post(form{file: j, conv: e.group, person: e.kid2.ID}); st != 200 {
		t.Errorf("sibling is not limited by the other's uploads: %d", st)
	}
	*e.now = e.now.Add(2 * time.Hour)
	e.upload(e.kid1.ID, e.group, j) // 3rd of the day
	if st, _ := e.post(form{file: j, conv: e.group, person: e.kid1.ID}); st != 429 {
		t.Errorf("daily: %d", st)
	}
	for i := 0; i < 4; i++ { // admin has the larger daily value and no hourly one
		e.upload(e.admin.ID, e.group, j)
	}
	if st, _ := e.post(form{file: j, conv: e.group, person: e.admin.ID}); st != 429 {
		t.Errorf("admin daily: %d", st)
	}
	*e.now = e.now.Add(25 * time.Hour)
	e.upload(e.kid1.ID, e.group, j)
}

func TestRefusedWhenDiskLow(t *testing.T) {
	e := newImgEnv(t, nil)
	e.c.SetImageStorage("", fakeFS{total: 100, free: 9})
	st, m := e.post(form{file: jpegBytes(t, 8, 8), conv: e.group, person: e.kid1.ID})
	if st != 507 || m["code"] != "storage_low" || m["error"] != nil {
		t.Errorf("%d %v", st, m)
	}
	e.c.SetImageStorage("", fakeFS{total: 100, free: 10})
	if st, _ := e.post(form{file: jpegBytes(t, 8, 8), conv: e.group, person: e.kid1.ID}); st != 200 {
		t.Errorf("10%% free: %d", st)
	}
}

func TestUploadRetryWithSameClientIdReturnsSameImage(t *testing.T) {
	e := newImgEnv(t, nil)
	j := jpegBytes(t, 40, 30)
	var wg sync.WaitGroup
	ids := make([]string, 10)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// ConcurrentUploads is 4: retry a busy answer like the outbox does.
			for try := 0; try < 100; try++ {
				st, m := e.post(form{file: j, thumb: j, conv: e.group, person: e.kid1.ID, clientID: "c-1"})
				if st == 200 {
					ids[i] = m["imageId"].(string)
					return
				}
				if st != 429 {
					t.Errorf("status %d %v", st, m)
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("ids differ: %v", ids)
		}
	}
	var rows int
	e.c.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_image`).Scan(&rows)
	var files int
	filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files++
		}
		return nil
	})
	if rows != 1 || files != 2 { // the image and its thumbnail
		t.Errorf("rows %d, files %d", rows, files)
	}
	// Another person's identical clientId is a different image.
	if id := e.upload(e.kid2.ID, e.group, j); id == ids[0] {
		t.Error("clientId must be per uploader")
	}
}

func TestAtMostFourConcurrentUploads(t *testing.T) {
	e := newImgEnv(t, nil)
	release := make(chan struct{})
	var wg sync.WaitGroup
	started := make(chan struct{}, 4)
	for i := 0; i < 4; i++ {
		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		go func() { // stall mid-body
			mw.WriteField("conv", strconv.FormatInt(e.group, 10))
			started <- struct{}{}
			<-release
			fw, _ := mw.CreateFormFile("file", "x")
			fw.Write(jpegBytes(t, 8, 8))
			mw.Close()
			pw.Close()
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.do(e.admin.ID, mw.FormDataContentType(), pr)
		}()
	}
	for i := 0; i < 4; i++ {
		<-started
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(e.c.images().sem) < 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	st, _ := e.post(form{file: jpegBytes(t, 8, 8), conv: e.group, person: e.kid1.ID})
	close(release)
	wg.Wait()
	if st != 429 {
		t.Errorf("fifth upload: %d, want 429", st)
	}
	if st, _ := e.post(form{file: jpegBytes(t, 8, 8), conv: e.group, person: e.kid1.ID}); st != 200 {
		t.Errorf("after the others finished: %d", st)
	}
}

type noWalkFS struct{ fakeFS }

func TestStorageStatsSumsFromTheTable(t *testing.T) {
	e := newImgEnv(t, nil)
	e.c.SetImageStorage("", noWalkFS{fakeFS{total: 1000, free: 400}}) // the interface has no ReadDir: nothing can walk
	e.upload(e.kid1.ID, e.group, jpegBytes(t, 8, 8))
	e.upload(e.kid1.ID, e.group, jpegBytes(t, 9, 9))
	ctx := context.Background()
	e.c.env.DB.Exec(`INSERT INTO chat_msg(conv_id, sender_id, kind, body, created_at) VALUES(?,?,?,?,?)`, e.group, e.kid1.ID, "text", "a", 1_700_000_000)
	e.c.env.DB.Exec(`INSERT INTO chat_msg(conv_id, sender_id, kind, body, created_at) VALUES(?,?,?,?,?)`, e.group, e.kid1.ID, "text", "b", 1_700_000_500)
	st, err := e.c.StorageStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var want int64
	e.c.env.DB.QueryRow(`SELECT SUM(bytes+thumb_bytes) FROM chat_image`).Scan(&want)
	if st.ImageCount != 2 || st.ChatImageBytes != want || want == 0 || st.MessageCount != 2 ||
		st.DiskTotal != 1000 || st.DiskFree != 400 || st.DBBytes <= 0 || st.Oldest.Unix() != 1_700_000_000 {
		t.Errorf("%+v (want bytes %d)", st, want)
	}
}

func TestFilesAndDirsAreOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	e := newImgEnv(t, nil)
	e.upload(e.kid1.ID, e.group, jpegBytes(t, 8, 8))
	filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		fi, _ := d.Info()
		if d.IsDir() && fi.Mode().Perm() != 0o700 || !d.IsDir() && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", p, fi.Mode())
		}
		return nil
	})
}

func TestAttachAndDeleteImageFiles(t *testing.T) {
	e := newImgEnv(t, nil)
	ctx := context.Background()
	id := e.upload(e.kid1.ID, e.group, jpegBytes(t, 8, 8))
	if err := e.c.AttachImage(ctx, id, e.direct[e.kid1.ID], e.kid1.ID); err == nil {
		t.Error("attach to another conversation")
	}
	if err := e.c.AttachImage(ctx, id, e.group, e.kid2.ID); err == nil {
		t.Error("attach by another person")
	}
	if err := e.c.AttachImage(ctx, id, e.group, e.kid1.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.c.AttachImage(ctx, id, e.group, e.kid1.ID); err != nil {
		t.Errorf("retry of the same attach: %v", err)
	}
	if err := e.c.DeleteImageFiles([]string{id, id, "nonsense"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.c.images().path(id, "jpg", false)); !os.IsNotExist(err) {
		t.Error("file still there")
	}
	var n int
	e.c.env.DB.QueryRow(`SELECT COUNT(*) FROM chat_image`).Scan(&n)
	if n != 0 {
		t.Error("row still there")
	}
}
