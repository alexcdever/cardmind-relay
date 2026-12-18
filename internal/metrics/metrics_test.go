package metrics

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/config"
)

func parseLines(t *testing.T, text string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 {
			t.Fatalf("metric line %q malformed", line)
		}
		v, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			t.Fatalf("metric %s value %q: %v", parts[0], parts[1], err)
		}
		out[parts[0]] = v
	}
	return out
}

func TestMetricsRenderAndUpdates(t *testing.T) {
	m := New()
	limits := config.Limits{
		MaxReservations:    11,
		MaxCircuitsPerPeer: 12,
		CircuitDuration:    13 * time.Second,
		CircuitBytes:       14,
		BufferSize:         512,
		MaxStreams:         16,
		MaxConnections:     17,
		MaxMemoryBytes:     18,
	}
	values := parseLines(t, m.Render(limits))
	wantInitial := map[string]int64{
		"cardmind_relay_active":                                      0,
		"cardmind_relay_reservations_total":                          0,
		"cardmind_relay_reservations_rejected_total":                 0,
		"cardmind_relay_reservations_active":                         0,
		"cardmind_relay_forwarded_connections_total":                 0,
		"cardmind_relay_forwarded_connections_rejected_total":        0,
		"cardmind_relay_forwarded_circuits_active":                   0,
		"cardmind_relay_forwarded_bytes_total":                       0,
		"cardmind_relay_forwarded_bytes_source_to_destination_total": 0,
		"cardmind_relay_forwarded_bytes_destination_to_source_total": 0,
		"cardmind_relay_limit_reservations":                          11,
		"cardmind_relay_limit_circuits_per_peer":                     12,
		"cardmind_relay_limit_circuit_duration_seconds":              13,
		"cardmind_relay_limit_circuit_bytes":                         14,
		"cardmind_relay_limit_buffer_size":                           512,
		"cardmind_relay_limit_max_streams":                           16,
		"cardmind_relay_limit_max_connections":                       17,
		"cardmind_relay_limit_max_memory_bytes":                      18,
	}
	if len(values) != len(wantInitial) {
		t.Fatalf("metric lines = %d, want %d: %v", len(values), len(wantInitial), values)
	}
	for key, want := range wantInitial {
		if values[key] != want {
			t.Fatalf("initial %s = %d, want %d", key, values[key], want)
		}
	}

	m.RelayStatus(true)
	values = parseLines(t, m.Render(limits))
	if values["cardmind_relay_active"] != 1 {
		t.Fatalf("active after enable = %d, want 1", values["cardmind_relay_active"])
	}
	m.RelayStatus(false)
	values = parseLines(t, m.Render(limits))
	if values["cardmind_relay_active"] != 0 {
		t.Fatalf("active after disable = %d, want 0", values["cardmind_relay_active"])
	}
	m.ReservationAllowed(false)
	values = parseLines(t, m.Render(limits))
	if values["cardmind_relay_reservations_active"] != 1 || values["cardmind_relay_reservations_total"] != 1 {
		t.Fatalf("after new reservation: %v", values)
	}
	m.ReservationAllowed(true)
	values = parseLines(t, m.Render(limits))
	if values["cardmind_relay_reservations_active"] != 1 || values["cardmind_relay_reservations_total"] != 2 {
		t.Fatalf("after renewed reservation: %v", values)
	}
	m.ReservationRejected()
	m.ReservationClosed(1)
	m.ConnectionOpened()
	m.ConnectionClosed()
	m.ConnectionRejected()
	m.BytesTransferred(130)
	m.BytesTransferred(7)
	m.BytesTransferredSourceToDestination(20)
	m.BytesTransferredDestinationToSource(30)
	values = parseLines(t, m.Render(limits))
	expects := map[string]int64{
		"cardmind_relay_reservations_total":                          2,
		"cardmind_relay_reservations_rejected_total":                 1,
		"cardmind_relay_reservations_active":                         0,
		"cardmind_relay_forwarded_connections_total":                 1,
		"cardmind_relay_forwarded_connections_rejected_total":        1,
		"cardmind_relay_forwarded_circuits_active":                   0,
		"cardmind_relay_forwarded_bytes_total":                       137,
		"cardmind_relay_forwarded_bytes_source_to_destination_total": 20,
		"cardmind_relay_forwarded_bytes_destination_to_source_total": 30,
	}
	for key, want := range expects {
		if values[key] != want {
			t.Fatalf("updated %s = %d, want %d", key, values[key], want)
		}
	}
}
