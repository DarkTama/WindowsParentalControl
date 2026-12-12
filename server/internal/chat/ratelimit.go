package chat

import (
	"net/http"
	"strconv"
	"time"

	"github.com/darktama/parentalcontrol/server/internal/ratelimit"
)

type coreState struct {
	msgs *ratelimit.Limiter
}

func newCoreState(c *Core) *coreState {
	n := c.env.Limits.MessagesPerMinute
	if n <= 0 {
		n = 20
	}
	return &coreState{msgs: ratelimit.New(ratelimit.PerMinute(float64(n)), n)}
}

// checkMessageRate takes one send token for the person; on refusal it returns
// false and the number of seconds to wait.
func (c *Core) checkMessageRate(personID int64) (bool, int) {
	ok, wait := c.state().msgs.Allow(strconv.FormatInt(personID, 10))
	if ok {
		return true, 0
	}
	secs := int((wait + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return false, secs
}

// allowMessage takes one send token for the person; on refusal it answers 429
// with Retry-After and returns false.
func (c *Core) allowMessage(w http.ResponseWriter, personID int64) bool {
	ok, secs := c.checkMessageRate(personID)
	if ok {
		return true
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	fail(w, http.StatusTooManyRequests, "rate_limited")
	return false
}
