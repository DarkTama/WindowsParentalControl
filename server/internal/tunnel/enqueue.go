package tunnel

import (
	"context"
	"encoding/json"
)

// Enqueue stores a child's offline ask on the PC's queue using the server's
// serialized OfflineQueue so limits and duplicate checks are enforced atomically.
func (s *Server) Enqueue(ctx context.Context, childSid, kind string, payload json.RawMessage) (int64, error) {
	return s.queue.Enqueue(ctx, childSid, kind, payload)
}
