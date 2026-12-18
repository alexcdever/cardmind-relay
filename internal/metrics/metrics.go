package metrics

import (
	"sync/atomic"

	"github.com/alexcdever/cardmind-relay/internal/config"
)

// Metrics holds relay counters exposed on the loopback management endpoint.
type Metrics struct {
	reservations         atomic.Int64
	reservationsRejected atomic.Int64
	activeReservations   atomic.Int64
	forwardedConnections atomic.Int64
	connectionsRejected  atomic.Int64
	activeCircuits       atomic.Int64
	forwardedBytes       atomic.Int64
}

// New returns a zeroed metrics registry.
func New() *Metrics {
	return &Metrics{}
}

func (m *Metrics) ReservationAllowed(renewal bool) {
	_ = renewal
}

func (m *Metrics) ReservationRejected() {}

func (m *Metrics) ReservationClosed(count int) {
	_ = count
}

func (m *Metrics) ConnectionOpened() {}

func (m *Metrics) ConnectionClosed() {}

func (m *Metrics) ConnectionRejected() {}

func (m *Metrics) BytesTransferred(count int) {
	_ = count
}

// Render returns the counter lines in a stable text format.
func (m *Metrics) Render(limits config.Limits) string {
	_ = limits
	return ""
}
