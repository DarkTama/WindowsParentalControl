package chat

import (
	"context"
	"path/filepath"
	"sync"
	"time"
)

// FS is the part of the filesystem the storage numbers need. Tests inject a
// fake with fixed sizes.
type FS interface {
	Statfs(path string) (total, free uint64, err error)
}

// Stats is the storage summary the admin page shows. Every number except the
// disk size comes from the tables; nothing walks a directory.
type Stats struct {
	DiskTotal      uint64
	DiskFree       uint64
	ChatImageBytes int64
	DBBytes        int64
	ImageCount     int64
	MessageCount   int64
	Oldest         time.Time // zero when there is no message
}

// imageState is the per-Core state of the image routes.
type imageState struct {
	root string // <data dir>/chat/img
	fs   FS
	sem  chan struct{}

	mu     sync.Mutex
	flight map[string]*sync.Mutex // one upload at a time per (uploader, clientId)
}

var imgStates sync.Map // *Core -> *imageState

func (c *Core) images() *imageState {
	if v, ok := imgStates.Load(c); ok {
		return v.(*imageState)
	}
	n := c.env.Limits.ConcurrentUploads
	if n <= 0 {
		n = 4
	}
	s := &imageState{
		root:   filepath.Join(filepath.Dir(c.env.DB.Path), "chat", "img"),
		fs:     osFS{},
		sem:    make(chan struct{}, n),
		flight: map[string]*sync.Mutex{},
	}
	v, _ := imgStates.LoadOrStore(c, s)
	return v.(*imageState)
}

// SetImageStorage overrides where images live and how free space is read.
// Empty root and nil fs keep the defaults. Used by tests and by an adapter
// that keeps media on another volume.
func (c *Core) SetImageStorage(root string, fs FS) {
	s := c.images()
	s.mu.Lock()
	defer s.mu.Unlock()
	if root != "" {
		s.root = root
	}
	if fs != nil {
		s.fs = fs
	}
}

// StorageStats sums the numbers from the tables and asks the filesystem only
// for the disk size.
func (c *Core) StorageStats(ctx context.Context) (Stats, error) {
	var st Stats
	s := c.images()
	if total, free, err := s.fs.Statfs(filepath.Dir(c.env.DB.Path)); err == nil {
		st.DiskTotal, st.DiskFree = total, free
	}
	db := c.env.DB
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(bytes + thumb_bytes), 0) FROM chat_image`).
		Scan(&st.ImageCount, &st.ChatImageBytes); err != nil {
		return st, err
	}
	var oldest int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MIN(created_at), 0) FROM chat_msg WHERE deleted_at IS NULL`).
		Scan(&st.MessageCount, &oldest); err != nil {
		return st, err
	}
	if oldest > 0 {
		st.Oldest = time.Unix(oldest, 0)
	}
	var pages, size int64
	if err := db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return st, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size); err != nil {
		return st, err
	}
	st.DBBytes = pages * size
	return st, nil
}
