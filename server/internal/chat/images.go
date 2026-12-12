package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"

	"golang.org/x/image/webp"
)

// ErrImageNotAttachable is returned by AttachImage when the image does not
// exist, belongs to someone else or to another conversation.
var ErrImageNotAttachable = errors.New("chat: image cannot be attached")

var (
	imageIDRe  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	clientIDRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
)

func init() {
	addRoutes(func(mux *http.ServeMux, c *Core) {
		mux.HandleFunc("POST /api/chat/images", c.handleImageUpload)
		mux.HandleFunc("GET /api/chat/img/{id}", c.handleImageServe)
	})
}

func imgErr(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func imgExt(mime string) string {
	if mime == "image/webp" {
		return "webp"
	}
	return "jpg"
}

func (s *imageState) path(id, ext string, thumb bool) string {
	name := id + "." + ext
	if thumb {
		name = id + ".t." + ext
	}
	return filepath.Join(s.root, id[0:2], id[2:4], name)
}

func readLimited(r io.Reader, max int64) ([]byte, bool, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(b)) > max {
		return nil, true, nil
	}
	return b, false, nil
}

type upload struct {
	file, thumb []byte
	conv        string
	clientID    string
}

func (c *Core) readUpload(w http.ResponseWriter, r *http.Request) (*upload, bool) {
	lim := c.env.Limits
	r.Body = http.MaxBytesReader(w, r.Body, lim.ImageMaxBytes+lim.ThumbMaxBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		imgErr(w, http.StatusBadRequest, "bad_request")
		return nil, false
	}
	u := &upload{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return u, true
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				imgErr(w, http.StatusRequestEntityTooLarge, "too_large")
			} else {
				imgErr(w, http.StatusBadRequest, "bad_request")
			}
			return nil, false
		}
		var limit int64 = 128
		switch part.FormName() {
		case "file":
			limit = lim.ImageMaxBytes
		case "thumb":
			limit = lim.ThumbMaxBytes
		}
		data, over, err := readLimited(part, limit)
		part.Close()
		if over {
			imgErr(w, http.StatusRequestEntityTooLarge, "too_large")
			return nil, false
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				imgErr(w, http.StatusRequestEntityTooLarge, "too_large")
			} else {
				imgErr(w, http.StatusBadRequest, "bad_request")
			}
			return nil, false
		}
		switch part.FormName() {
		case "file":
			u.file = data
		case "thumb":
			u.thumb = data
		case "conv":
			u.conv = string(data)
		case "clientId":
			u.clientID = string(data)
		}
	}
}

// checkImage validates one image (magic bytes, header-only dimensions, side
// cap), strips its metadata and returns the clean bytes.
func checkImage(b []byte, maxSide int) (clean []byte, format string, w, h int, status int, code string) {
	format = sniffImage(b)
	if format == "" {
		return nil, "", 0, 0, http.StatusUnsupportedMediaType, "unsupported_type"
	}
	cfg, err := decodeConfig(format, b)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, "", 0, 0, http.StatusUnprocessableEntity, "bad_image"
	}
	if cfg.Width > maxSide || cfg.Height > maxSide {
		return nil, "", 0, 0, http.StatusUnprocessableEntity, "too_big_dimensions"
	}
	clean, err = stripImage(format, b)
	if err != nil {
		return nil, "", 0, 0, http.StatusUnprocessableEntity, "bad_image"
	}
	if cfg2, err := decodeConfig(format, clean); err != nil || cfg2.Width != cfg.Width || cfg2.Height != cfg.Height {
		return nil, "", 0, 0, http.StatusUnprocessableEntity, "bad_image"
	}
	return clean, format, cfg.Width, cfg.Height, 0, ""
}

func decodeConfig(format string, b []byte) (image.Config, error) {
	if format == imgJPEG {
		return jpeg.DecodeConfig(bytes.NewReader(b))
	}
	return webp.DecodeConfig(bytes.NewReader(b))
}

type imageAnswer struct {
	ImageID string `json:"imageId"`
	W       int    `json:"w"`
	H       int    `json:"h"`
}

func writeImageAnswer(w http.ResponseWriter, a imageAnswer) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a)
}

func (c *Core) handleImageUpload(w http.ResponseWriter, r *http.Request) {
	p, ok := c.env.Authenticate(r)
	if !ok {
		imgErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if p.NeedsPin {
		imgErr(w, http.StatusLocked, "pin_required")
		return
	}
	s := c.images()
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		w.Header().Set("Retry-After", "5")
		imgErr(w, http.StatusTooManyRequests, "busy")
		return
	}
	u, ok := c.readUpload(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	convID, err := strconv.ParseInt(u.conv, 10, 64)
	if err != nil || convID <= 0 || len(u.file) == 0 {
		imgErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if u.clientID != "" && !clientIDRe.MatchString(u.clientID) {
		imgErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !c.CanRead(ctx, p, convID) {
		imgErr(w, http.StatusForbidden, "forbidden")
		return
	}
	m, _ := c.Member(ctx, convID, p.PersonID)
	cv, err := c.Conv(ctx, convID)
	if err != nil || m == nil || !c.env.Policy.CanPost(p, cv, m) {
		imgErr(w, http.StatusForbidden, "forbidden")
		return
	}

	if u.clientID != "" { // a retry never stores the file twice
		unlock := s.lockFlight(strconv.FormatInt(p.PersonID, 10) + "|" + u.clientID)
		defer unlock()
		if a, found := c.imageByClientID(ctx, p.PersonID, u.clientID); found {
			writeImageAnswer(w, a)
			return
		}
	}

	if status, code := c.uploadAllowed(ctx, p, s); status != 0 {
		imgErr(w, status, code)
		return
	}

	clean, format, iw, ih, status, code := checkImage(u.file, c.env.Limits.ImageMaxSide)
	if status != 0 {
		imgErr(w, status, code)
		return
	}
	var cleanThumb []byte
	if len(u.thumb) > 0 {
		var tf string
		cleanThumb, tf, _, _, status, code = checkImage(u.thumb, c.env.Limits.ThumbMaxSide)
		if status == 0 && tf != format {
			status, code = http.StatusUnprocessableEntity, "bad_image"
		}
		if status != 0 {
			imgErr(w, status, code)
			return
		}
	}

	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		imgErr(w, http.StatusInternalServerError, "internal")
		return
	}
	id := hex.EncodeToString(raw[:])
	mime := "image/jpeg"
	if format == imgWebP {
		mime = "image/webp"
	}
	ext := imgExt(mime)
	if err := s.store(id, ext, clean, cleanThumb); err != nil {
		if c.env.Log != nil {
			c.env.Log.Error("chat: image write failed")
		}
		imgErr(w, http.StatusInternalServerError, "internal")
		return
	}
	var cid any
	if u.clientID != "" {
		cid = u.clientID
	}
	_, err = c.env.DB.ExecContext(ctx, `INSERT INTO chat_image(id, conv_id, uploader_id, mime, bytes, thumb_bytes, w, h, created_at, client_id)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, id, convID, p.PersonID, mime, len(clean), len(cleanThumb), iw, ih, c.env.Now().Unix(), cid)
	if err != nil {
		s.remove(id, ext)
		if u.clientID != "" {
			if a, found := c.imageByClientID(ctx, p.PersonID, u.clientID); found {
				writeImageAnswer(w, a)
				return
			}
		}
		imgErr(w, http.StatusInternalServerError, "internal")
		return
	}
	writeImageAnswer(w, imageAnswer{ImageID: id, W: iw, H: ih})
}

func (s *imageState) lockFlight(key string) func() {
	s.mu.Lock()
	m := s.flight[key]
	if m == nil {
		m = &sync.Mutex{}
		s.flight[key] = m
	}
	s.mu.Unlock()
	m.Lock()
	return func() {
		m.Unlock()
		s.mu.Lock()
		delete(s.flight, key) // a late waiter re-checks the table, so dropping the entry is safe
		s.mu.Unlock()
	}
}

func (c *Core) imageByClientID(ctx context.Context, person int64, clientID string) (imageAnswer, bool) {
	var a imageAnswer
	err := c.env.DB.QueryRowContext(ctx, `SELECT id, w, h FROM chat_image WHERE uploader_id=? AND client_id=?`, person, clientID).
		Scan(&a.ImageID, &a.W, &a.H)
	return a, err == nil
}

// uploadAllowed applies the per-sender day and hour limits and the free-disk
// check. It returns a zero status when the upload may go on.
func (c *Core) uploadAllowed(ctx context.Context, p Principal, s *imageState) (int, string) {
	lim := c.env.Limits
	now := c.env.Now().Unix()
	day, hour := lim.ImagesPerDay, lim.ImagesPerHour
	if p.Role == "admin" {
		day, hour = lim.AdminImagesPerDay, 0
	}
	var nDay, nHour int
	if err := c.env.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(created_at >= ?), 0) FROM chat_image WHERE uploader_id=? AND created_at >= ?`,
		now-3600, p.PersonID, now-86400).Scan(&nDay, &nHour); err != nil {
		return http.StatusInternalServerError, "internal"
	}
	if (day > 0 && nDay >= day) || (hour > 0 && nHour >= hour) {
		return http.StatusTooManyRequests, "image_limit"
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return http.StatusInternalServerError, "internal"
	}
	if total, free, err := s.fs.Statfs(s.root); err == nil && total > 0 &&
		free*100 < total*uint64(lim.MinFreeDiskPercent) {
		return http.StatusInsufficientStorage, "storage_low"
	}
	return 0, ""
}

// store writes the files through a temporary file on the same volume and a
// rename, so a reader never sees half a file.
func (s *imageState) store(id, ext string, file, thumb []byte) error {
	dir := filepath.Dir(s.path(id, ext, false))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := s.put(s.path(id, ext, false), file); err != nil {
		return err
	}
	if len(thumb) > 0 {
		if err := s.put(s.path(id, ext, true), thumb); err != nil {
			s.remove(id, ext)
			return err
		}
	}
	return nil
}

func (s *imageState) put(dst string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".up-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = os.Rename(name, dst)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

func (s *imageState) remove(id, ext string) {
	os.Remove(s.path(id, ext, false))
	os.Remove(s.path(id, ext, true))
}

func (c *Core) handleImageServe(w http.ResponseWriter, r *http.Request) {
	p, ok := c.env.Authenticate(r)
	if !ok {
		imgErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if p.NeedsPin {
		imgErr(w, http.StatusLocked, "pin_required")
		return
	}
	id := r.PathValue("id")
	if !imageIDRe.MatchString(id) {
		imgErr(w, http.StatusNotFound, "not_found")
		return
	}
	var (
		conv     sql.NullInt64
		uploader int64
		mime     string
		attached sql.NullInt64
		thumbN   int64
	)
	err := c.env.DB.QueryRowContext(r.Context(), `SELECT conv_id, uploader_id, mime, attached_at, thumb_bytes FROM chat_image WHERE id=?`, id).
		Scan(&conv, &uploader, &mime, &attached, &thumbN)
	if err != nil {
		imgErr(w, http.StatusNotFound, "not_found")
		return
	}
	// An unattached image belongs to its uploader alone; an attached one to
	// whoever may read its conversation.
	if !attached.Valid {
		if uploader != p.PersonID {
			imgErr(w, http.StatusNotFound, "not_found")
			return
		}
	} else if !conv.Valid || !c.CanRead(r.Context(), p, conv.Int64) {
		imgErr(w, http.StatusNotFound, "not_found")
		return
	}
	s := c.images()
	ext := imgExt(mime)
	thumb := r.URL.Query().Get("t") == "1" && thumbN > 0
	f, err := os.Open(s.path(id, ext, thumb))
	if err != nil {
		imgErr(w, http.StatusNotFound, "not_found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		imgErr(w, http.StatusNotFound, "not_found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Disposition", "inline")
	h.Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	_, _ = io.Copy(w, f)
}

// AttachImage marks an uploaded image as used by a message of convID. Only
// the uploader may attach it, only to the conversation it was uploaded for.
// Attaching twice is not an error (a retried send).
func (c *Core) AttachImage(ctx context.Context, imageID string, convID, uploader int64) error {
	if !imageIDRe.MatchString(imageID) {
		return ErrImageNotAttachable
	}
	res, err := c.env.DB.ExecContext(ctx, `UPDATE chat_image SET attached_at=? WHERE id=? AND uploader_id=? AND conv_id=? AND attached_at IS NULL`,
		c.env.Now().Unix(), imageID, uploader, convID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	var one int
	err = c.env.DB.QueryRowContext(ctx, `SELECT 1 FROM chat_image WHERE id=? AND uploader_id=? AND conv_id=?`, imageID, uploader, convID).Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrImageNotAttachable
		}
		return err
	}
	return nil
}

// DeleteImageFiles removes the files and rows of the given images. Missing
// files are fine, so a run that was killed halfway can be repeated. The first
// real error is returned after every id was tried.
func (c *Core) DeleteImageFiles(ids []string) error {
	s := c.images()
	var first error
	for _, id := range ids {
		if !imageIDRe.MatchString(id) {
			continue
		}
		var mime string
		err := c.env.DB.QueryRow(`SELECT mime FROM chat_image WHERE id=?`, id).Scan(&mime)
		if errors.Is(err, sql.ErrNoRows) {
			// row gone: try both extensions so a leftover file does not stay
			for _, ext := range []string{"webp", "jpg"} {
				s.remove(id, ext)
			}
			continue
		}
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		s.remove(id, imgExt(mime))
		if _, err := c.env.DB.Exec(`DELETE FROM chat_image WHERE id=?`, id); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// OrphanImages lists up to limit images that were never attached and are
// older than Limits.OrphanImageAge, for the retention job.
func (c *Core) OrphanImages(ctx context.Context, limit int) ([]string, error) {
	rows, err := c.env.DB.QueryContext(ctx, `SELECT id FROM chat_image WHERE attached_at IS NULL AND created_at < ? ORDER BY created_at LIMIT ?`,
		c.env.Now().Add(-c.env.Limits.OrphanImageAge).Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
