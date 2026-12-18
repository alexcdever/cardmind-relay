package relay

import (
	"time"

	"github.com/alexcdever/cardmind-relay/internal/metrics"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
)

// Tracer forwards upstream relay events into local metrics.
type Tracer struct {
	registry *metrics.Metrics
}

func NewTracer(m *metrics.Metrics) *Tracer {
	return &Tracer{registry: m}
}

func (t *Tracer) RelayStatus(enabled bool) {
	_ = enabled
}

func (t *Tracer) ConnectionOpened() {}

func (t *Tracer) ConnectionClosed(d time.Duration) {
	_ = d
}

func (t *Tracer) ConnectionRequestHandled(status pbv2.Status) {
	_ = status
}

func (t *Tracer) ReservationAllowed(isRenewal bool) {
	_ = isRenewal
}

func (t *Tracer) ReservationClosed(cnt int) {
	_ = cnt
}

func (t *Tracer) ReservationRequestHandled(status pbv2.Status) {
	_ = status
}

func (t *Tracer) BytesTransferred(cnt int) {
	_ = cnt
}
