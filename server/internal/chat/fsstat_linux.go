//go:build linux

package chat

import "syscall"

type osFS struct{}

// Statfs reports the size and the space available to unprivileged writers of
// the filesystem that holds path.
func (osFS) Statfs(path string) (total, free uint64, err error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, 0, err
	}
	bs := uint64(s.Bsize)
	return s.Blocks * bs, s.Bavail * bs, nil
}
