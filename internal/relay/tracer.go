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
	t.registry.RelayStatus(enabled)
}

func (t *Tracer) ConnectionOpened() {
	t.registry.ConnectionOpened()
}

func (t *Tracer) ConnectionClosed(_ time.Duration) {
	t.registry.ConnectionClosed()
}

func (t *Tracer) ConnectionRequestHandled(status pbv2.Status) {
	if status != pbv2.Status_OK {
		t.registry.ConnectionRejected()
	}
}

func (t *Tracer) ReservationAllowed(isRenewal bool) {
	t.registry.ReservationAllowed(isRenewal)
}

func (t *Tracer) ReservationClosed(cnt int) {
	t.registry.ReservationClosed(cnt)
}

func (t *Tracer) ReservationRequestHandled(status pbv2.Status) {
	if status != pbv2.Status_OK {
		t.registry.ReservationRejected()
	}
}

func (t *Tracer) BytesTransferred(cnt int) {
	t.registry.BytesTransferred(cnt)
}
