package metrics

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/config"
)

// Metrics holds relay counters exposed on the loopback management endpoint.
type Metrics struct {
	relayActive          atomic.Int64
	reservations         atomic.Int64
	reservationsRejected atomic.Int64
	activeReservations   atomic.Int64
	forwardedConnections atomic.Int64
	connectionsRejected  atomic.Int64
	activeCircuits       atomic.Int64
	forwardedBytes       atomic.Int64
	sourceToDestination  atomic.Int64
	destinationToSource  atomic.Int64
}

// New returns a zeroed metrics registry.
func New() *Metrics {
	return &Metrics{}
}

func (m *Metrics) RelayStatus(enabled bool) {
	if enabled {
		m.relayActive.Store(1)
	} else {
		m.relayActive.Store(0)
	}
}

func (m *Metrics) ReservationAllowed(renewal bool) {
	m.reservations.Add(1)
	if !renewal {
		m.activeReservations.Add(1)
	}
}

func (m *Metrics) ReservationRejected() {
	m.reservationsRejected.Add(1)
}

func (m *Metrics) ReservationClosed(count int) {
	m.activeReservations.Add(-int64(count))
}

func (m *Metrics) ConnectionOpened() {
	m.forwardedConnections.Add(1)
	m.activeCircuits.Add(1)
}

func (m *Metrics) ConnectionClosed() {
	m.activeCircuits.Add(-1)
}

func (m *Metrics) ConnectionRejected() {
	m.connectionsRejected.Add(1)
}

func (m *Metrics) BytesTransferred(count int) {
	m.forwardedBytes.Add(int64(count))
}

func (m *Metrics) BytesTransferredSourceToDestination(count int) {
	m.sourceToDestination.Add(int64(count))
}

func (m *Metrics) BytesTransferredDestinationToSource(count int) {
	m.destinationToSource.Add(int64(count))
}

// Render returns the counter lines in a stable text format.
func (m *Metrics) Render(limits config.Limits) string {
	var out strings.Builder
	fmt.Fprintf(&out, "cardmind_relay_active %d\n", m.relayActive.Load())
	fmt.Fprintf(&out, "cardmind_relay_reservations_total %d\n", m.reservations.Load())
	fmt.Fprintf(&out, "cardmind_relay_reservations_rejected_total %d\n", m.reservationsRejected.Load())
	fmt.Fprintf(&out, "cardmind_relay_reservations_active %d\n", m.activeReservations.Load())
	fmt.Fprintf(&out, "cardmind_relay_forwarded_connections_total %d\n", m.forwardedConnections.Load())
	fmt.Fprintf(&out, "cardmind_relay_forwarded_connections_rejected_total %d\n", m.connectionsRejected.Load())
	fmt.Fprintf(&out, "cardmind_relay_forwarded_circuits_active %d\n", m.activeCircuits.Load())
	fmt.Fprintf(&out, "cardmind_relay_forwarded_bytes_total %d\n", m.forwardedBytes.Load())
	fmt.Fprintf(&out, "cardmind_relay_forwarded_bytes_source_to_destination_total %d\n", m.sourceToDestination.Load())
	fmt.Fprintf(&out, "cardmind_relay_forwarded_bytes_destination_to_source_total %d\n", m.destinationToSource.Load())
	fmt.Fprintf(&out, "cardmind_relay_limit_reservations %d\n", limits.MaxReservations)
	fmt.Fprintf(&out, "cardmind_relay_limit_circuits_per_peer %d\n", limits.MaxCircuitsPerPeer)
	fmt.Fprintf(&out, "cardmind_relay_limit_circuit_duration_seconds %d\n", int64(limits.CircuitDuration/time.Second))
	fmt.Fprintf(&out, "cardmind_relay_limit_circuit_bytes %d\n", limits.CircuitBytes)
	fmt.Fprintf(&out, "cardmind_relay_limit_buffer_size %d\n", limits.BufferSize)
	fmt.Fprintf(&out, "cardmind_relay_limit_max_streams %d\n", limits.MaxStreams)
	fmt.Fprintf(&out, "cardmind_relay_limit_max_connections %d\n", limits.MaxConnections)
	fmt.Fprintf(&out, "cardmind_relay_limit_max_memory_bytes %d\n", limits.MaxMemoryBytes)
	return out.String()
}
