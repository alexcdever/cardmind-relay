package relay

import (
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

// Grants stores the in-memory peer -> token expiry bindings created by the
// relay authentication stream. Entries are removed lazily on access.
type Grants struct {
	mu      sync.Mutex
	expires map[peer.ID]time.Time
	now     func() time.Time
}

// NewGrants returns an empty grant store using the wall clock.
func NewGrants() *Grants {
	return NewGrantsWithClock(time.Now)
}

// NewGrantsWithClock returns an empty grant store with an injectable clock.
func NewGrantsWithClock(now func() time.Time) *Grants {
	if now == nil {
		now = time.Now
	}
	return &Grants{expires: make(map[peer.ID]time.Time), now: now}
}

// Bind records a peer token expiry.
func (g *Grants) Bind(p peer.ID, expiry time.Time) {
	if g == nil || p == "" || !expiry.After(g.now()) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.expires[p] = expiry
}

// Allowed reports whether the peer has an unexpired binding. Expired entries
// are deleted on access.
func (g *Grants) Allowed(p peer.ID) bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	expiry, ok := g.expires[p]
	if !ok {
		return false
	}
	if !expiry.After(g.now()) {
		delete(g.expires, p)
		return false
	}
	return true
}

func (g *Grants) expiry(p peer.ID) (time.Time, bool) {
	if g == nil {
		return time.Time{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	expiry, ok := g.expires[p]
	if !ok || !expiry.After(g.now()) {
		if ok {
			delete(g.expires, p)
		}
		return time.Time{}, false
	}
	return expiry, true
}
