//go:build !linux

package chat

import "errors"

type osFS struct{}

// Statfs is a stub off Linux (development builds on Windows). The upload
// path treats the error as "unknown" and does not refuse.
func (osFS) Statfs(string) (uint64, uint64, error) {
	return 0, 0, errors.New("statfs is not available on this platform")
}
