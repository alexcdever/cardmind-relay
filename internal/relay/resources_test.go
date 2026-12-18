package relay

import (
	"testing"

	"github.com/alexcdever/cardmind-relay/internal/config"
	rcmgr "github.com/libp2p/go-libp2p/p2p/host/resource-manager"
)

func TestResourceLimitsForMapsEveryBound(t *testing.T) {
	limits := config.Limits{
		MaxStreams:     71,
		MaxConnections: 23,
		MaxMemoryBytes: 19 << 20,
	}
	rl := resourceLimitsFor(limits)
	if rl.Streams != rcmgr.LimitVal(71) || rl.StreamsInbound != rcmgr.LimitVal(71) || rl.StreamsOutbound != rcmgr.LimitVal(71) {
		t.Fatalf("stream limits = %+v", rl)
	}
	if rl.Conns != rcmgr.LimitVal(23) || rl.ConnsInbound != rcmgr.LimitVal(23) || rl.ConnsOutbound != rcmgr.LimitVal(23) {
		t.Fatalf("conn limits = %+v", rl)
	}
	if rl.Memory != rcmgr.LimitVal64(19<<20) {
		t.Fatalf("memory limit = %v", rl.Memory)
	}
	defaults := resourceLimitsFor(config.DefaultLimits())
	if defaults.Streams != 64 || defaults.Conns != 32 || defaults.Memory != 32<<20 {
		t.Fatalf("default resource limits = %+v", defaults)
	}
}
