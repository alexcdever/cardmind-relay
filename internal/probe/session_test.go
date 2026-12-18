package probe

import (
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

func TestValidateExchangeConn(t *testing.T) {
	expected := mustPeer(t, testPeerID(t))
	other := mustPeer(t, testPeerID(t))
	base := connInfo{
		remotePeer: expected,
		expected:   expected,
		limited:    true,
		remoteAddr: "/ip4/127.0.0.1/tcp/1/ws/p2p/" + expected.String() + "/p2p-circuit",
		transport:  "p2p-circuit",
		security:   "/noise",
	}
	cases := []struct {
		name    string
		mutate  func(info *connInfo)
		inbound bool
		wantErr bool
	}{
		{"inbound valid circuit", func(info *connInfo) {}, true, false},
		{"inbound valid upstream tcp transport", func(info *connInfo) { info.transport = "tcp" }, true, false},
		{"inbound empty transport", func(info *connInfo) { info.transport = "" }, true, true},
		{"inbound wrong transport", func(info *connInfo) { info.transport = "ws" }, true, true},
		{"inbound wrong security", func(info *connInfo) { info.security = "/tls" }, true, true},
		{"inbound empty security", func(info *connInfo) { info.security = "" }, true, true},
		{"outbound valid noise", func(info *connInfo) {}, false, false},
		{"outbound valid empty security", func(info *connInfo) { info.security = "" }, false, false},
		{"outbound wrong security", func(info *connInfo) { info.security = "/tls" }, false, true},
		{"outbound tcp transport", func(info *connInfo) { info.transport = "tcp" }, false, true},
		{"outbound empty transport", func(info *connInfo) { info.transport = "" }, false, true},
		{"wrong remote peer", func(info *connInfo) { info.remotePeer = other }, false, true},
		{"not limited", func(info *connInfo) { info.limited = false }, false, true},
		{"not circuit path", func(info *connInfo) { info.remoteAddr = "/ip4/127.0.0.1/tcp/1/ws" }, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := base
			tc.mutate(&info)
			transport, security, err := validateExchangeConn(info, tc.inbound)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("validateExchangeConn accepted %s", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("validateExchangeConn rejected valid %s: %v", tc.name, err)
			}
			if transport != "p2p-circuit" || security != "/noise" {
				t.Fatalf("transport/security = %q/%q", transport, security)
			}
		})
	}
	_ = peer.ID("")
}
