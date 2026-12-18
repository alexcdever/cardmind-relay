package relay

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/metrics"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
)

func readMetrics(t *testing.T, m *metrics.Metrics) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(m.Render(config.DefaultLimits())), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 2 {
			t.Fatalf("bad metric line %q", line)
		}
		v, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		out[parts[0]] = v
	}
	return out
}

func TestTracerUpdatesMetrics(t *testing.T) {
	m := metrics.New()
	tr := NewTracer(m)
	tr.RelayStatus(true)
	if got := readMetrics(t, m)["cardmind_relay_active"]; got != 1 {
		t.Fatalf("active after RelayStatus(true) = %d, want 1", got)
	}
	tr.RelayStatus(false)
	tr.ReservationAllowed(false)
	tr.ReservationAllowed(true)
	tr.ReservationRequestHandled(pbv2.Status_OK)
	tr.ReservationRequestHandled(pbv2.Status_PERMISSION_DENIED)
	tr.ReservationRequestHandled(pbv2.Status_RESERVATION_REFUSED)
	tr.ReservationClosed(1)
	tr.ConnectionOpened()
	tr.ConnectionRequestHandled(pbv2.Status_OK)
	tr.ConnectionRequestHandled(pbv2.Status_NO_RESERVATION)
	tr.ConnectionRequestHandled(pbv2.Status_CONNECTION_FAILED)
	tr.ConnectionClosed(time.Second)
	tr.BytesTransferred(11)
	tr.BytesTransferred(4)
	got := readMetrics(t, m)
	want := map[string]int64{
		"cardmind_relay_reservations_total":                   2,
		"cardmind_relay_reservations_rejected_total":          2,
		"cardmind_relay_reservations_active":                  0,
		"cardmind_relay_forwarded_connections_total":          1,
		"cardmind_relay_forwarded_connections_rejected_total": 2,
		"cardmind_relay_forwarded_circuits_active":            0,
		"cardmind_relay_forwarded_bytes_total":                15,
	}
	for key, v := range want {
		if got[key] != v {
			t.Fatalf("metric %s = %d, want %d", key, got[key], v)
		}
	}
}
