package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/record"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/proto"
	ma "github.com/multiformats/go-multiaddr"
)

type voucherFixture struct {
	relayAddr RelayAddr
	relayPriv crypto.PrivKey
	localID   peer.ID
	otherID   peer.ID
	now       time.Time
}

func newVoucherFixture(t *testing.T) voucherFixture {
	t.Helper()
	relayPriv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	relayID, err := peer.IDFromPrivateKey(relayPriv)
	if err != nil {
		t.Fatal(err)
	}
	relayAddr, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID.String())
	if err != nil {
		t.Fatal(err)
	}
	localPriv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	localID, err := peer.IDFromPrivateKey(localPriv)
	if err != nil {
		t.Fatal(err)
	}
	otherPriv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := peer.IDFromPrivateKey(otherPriv)
	if err != nil {
		t.Fatal(err)
	}
	return voucherFixture{relayAddr: relayAddr, relayPriv: relayPriv, localID: localID, otherID: otherID, now: time.Unix(1_700_000_000, 0)}
}

func (f voucherFixture) seal(t *testing.T, key crypto.PrivKey, voucher *proto.ReservationVoucher) []byte {
	t.Helper()
	env, err := record.Seal(voucher, key)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := env.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

func (f voucherFixture) announcement(t *testing.T, raw string) []byte {
	t.Helper()
	addr, err := ma.NewMultiaddr(raw)
	if err != nil {
		t.Fatalf("bad test announcement %q: %v", raw, err)
	}
	return addr.Bytes()
}

func (f voucherFixture) validReservation(t *testing.T) (*pbv2.Reservation, *pbv2.Limit) {
	t.Helper()
	expire := uint64(f.now.Add(5 * time.Minute).Unix())
	voucher := &proto.ReservationVoucher{
		Relay:      f.relayAddr.RelayID,
		Peer:       f.localID,
		Expiration: f.now.Add(5 * time.Minute),
	}
	announce := f.announcement(t, "/dns/relay.example.com/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String())
	duration := uint32(300)
	data := uint64(1 << 20)
	return &pbv2.Reservation{
		Expire:  &expire,
		Addrs:   [][]byte{announce},
		Voucher: f.seal(t, f.relayPriv, voucher),
	}, &pbv2.Limit{Duration: &duration, Data: &data}
}

func TestValidateReservationAcceptsValidVoucherAndAnnouncement(t *testing.T) {
	f := newVoucherFixture(t)
	rsvp, limit := f.validReservation(t)
	info, err := ValidateReservation(rsvp, limit, f.relayAddr, f.localID, f.now)
	if err != nil {
		t.Fatalf("ValidateReservation: %v", err)
	}
	if !info.Expiration.Equal(f.now.Add(5*time.Minute)) || !info.VoucherExpiration.Equal(f.now.Add(5*time.Minute)) {
		t.Fatalf("expiration = %v / %v", info.Expiration, info.VoucherExpiration)
	}
	if info.LimitDuration != 300*time.Second || info.LimitData != 1<<20 {
		t.Fatalf("limits = %v / %d", info.LimitDuration, info.LimitData)
	}
	want := "/dns/relay.example.com/tcp/443/tls/ws/p2p/" + f.relayAddr.RelayID.String()
	if len(info.AnnounceAddrs) != 1 || info.AnnounceAddrs[0] != want {
		t.Fatalf("announce = %v, want %s", info.AnnounceAddrs, want)
	}
}

func TestValidateReservationAcceptsCaseInsensitiveAnnouncementDomain(t *testing.T) {
	f := newVoucherFixture(t)
	rsvp, limit := f.validReservation(t)
	rsvp.Addrs = [][]byte{f.announcement(t, "/dns/RELAY.EXAMPLE.COM/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String())}
	info, err := ValidateReservation(rsvp, limit, f.relayAddr, f.localID, f.now)
	if err != nil {
		t.Fatalf("ValidateReservation uppercase domain: %v", err)
	}
	if len(info.AnnounceAddrs) != 1 || info.AnnounceAddrs[0] != "/dns/RELAY.EXAMPLE.COM/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String() {
		t.Fatalf("announce = %v", info.AnnounceAddrs)
	}
}

func TestValidateReservationRejectsBadVoucherLimitsAndAnnouncement(t *testing.T) {
	f := newVoucherFixture(t)
	otherKey, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	build := func(t *testing.T, mutate func(rsvp *pbv2.Reservation, limit *pbv2.Limit, rawVoucher *[]byte)) (*pbv2.Reservation, *pbv2.Limit, []byte) {
		t.Helper()
		rsvp, limit := f.validReservation(t)
		raw := append([]byte(nil), rsvp.Voucher...)
		mutate(rsvp, limit, &raw)
		return rsvp, limit, raw
	}
	cases := []struct {
		name   string
		mutate func(rsvp *pbv2.Reservation, limit *pbv2.Limit, rawVoucher *[]byte)
	}{
		{"nil reservation", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {}},
		{"expire zero", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			zero := uint64(0)
			rsvp.Expire = &zero
		}},
		{"expire past", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			past := uint64(f.now.Add(-time.Second).Unix())
			rsvp.Expire = &past
		}},
		{"expire equal now", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			eq := uint64(f.now.Unix())
			rsvp.Expire = &eq
		}},
		{"nil limit", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {}},
		{"zero duration", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			zero := uint32(0)
			limit.Duration = &zero
		}},
		{"zero data", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			zero := uint64(0)
			limit.Data = &zero
		}},
		{"missing voucher", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Voucher = nil
		}},
		{"garbage voucher", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Voucher = []byte("not an envelope")
		}},
		{"wrong signer key", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			voucher := &proto.ReservationVoucher{Relay: f.relayAddr.RelayID, Peer: f.localID, Expiration: f.now.Add(5 * time.Minute)}
			rsvp.Voucher = f.seal(t, otherKey, voucher)
		}},
		{"voucher relay mismatch", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			voucher := &proto.ReservationVoucher{Relay: f.otherID, Peer: f.localID, Expiration: f.now.Add(5 * time.Minute)}
			rsvp.Voucher = f.seal(t, f.relayPriv, voucher)
		}},
		{"voucher peer mismatch", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			voucher := &proto.ReservationVoucher{Relay: f.relayAddr.RelayID, Peer: f.otherID, Expiration: f.now.Add(5 * time.Minute)}
			rsvp.Voucher = f.seal(t, f.relayPriv, voucher)
		}},
		{"voucher expired", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			voucher := &proto.ReservationVoucher{Relay: f.relayAddr.RelayID, Peer: f.localID, Expiration: f.now.Add(-time.Second)}
			rsvp.Voucher = f.seal(t, f.relayPriv, voucher)
		}},
		{"voucher equal now", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			voucher := &proto.ReservationVoucher{Relay: f.relayAddr.RelayID, Peer: f.localID, Expiration: f.now}
			rsvp.Voucher = f.seal(t, f.relayPriv, voucher)
		}},
		{"no announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = nil
		}},
		{"two announcements", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = append(rsvp.Addrs, append([]byte(nil), rsvp.Addrs[0]...))
		}},
		{"malformed announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{{0xff, 0xff}}
		}},
		{"loopback announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/ip4/127.0.0.1/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String())}
		}},
		{"wrong port announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns/relay.example.com/tcp/8443/tls/ws/p2p/"+f.relayAddr.RelayID.String())}
		}},
		{"missing tls announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns/relay.example.com/tcp/443/ws/p2p/"+f.relayAddr.RelayID.String())}
		}},
		{"extra protocol announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns/relay.example.com/tcp/443/tls/ws/http-path/relay/p2p/"+f.relayAddr.RelayID.String())}
		}},
		{"wrong domain announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns/other.example.com/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String())}
		}},
		{"reserved announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns/relay.onion/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String())}
		}},
		{"ip literal announcement", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns/127.0.0.1/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String())}
		}},
		{"wrong announce peer", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns/relay.example.com/tcp/443/tls/ws/p2p/"+f.otherID.String())}
		}},
		{"wrong announce dns proto", func(rsvp *pbv2.Reservation, limit *pbv2.Limit, raw *[]byte) {
			rsvp.Addrs = [][]byte{f.announcement(t, "/dns4/relay.example.com/tcp/443/tls/ws/p2p/"+f.relayAddr.RelayID.String())}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rsvp, limit, raw := build(t, tc.mutate)
			if tc.name == "nil reservation" {
				rsvp = nil
			}
			if tc.name == "nil limit" {
				limit = nil
			}
			_, err := ValidateReservation(rsvp, limit, f.relayAddr, f.localID, f.now)
			if err == nil {
				t.Fatalf("ValidateReservation accepted invalid case %s", tc.name)
			}
			if strings.Contains(err.Error(), "voucher=AAAA") || bytes.Contains([]byte(err.Error()), raw) {
				t.Fatalf("error leaked voucher bytes: %v", err)
			}
		})
	}
}

func TestReserveFailsWithoutRelayConnection(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := dir + "/client.key"
	if _, err := identity.Init(keyPath); err != nil {
		t.Fatal(err)
	}
	id, err := identity.Load(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	relayID := testPeerID(t)
	expected, err := peer.Decode(testPeerID(t))
	if err != nil {
		t.Fatal(err)
	}
	relay, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHost(id, relay, expected, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err = Reserve(ctx, h, relay, id.ID)
	if err == nil || !strings.Contains(err.Error(), "reservation stream") {
		t.Fatalf("Reserve without connection error = %v", err)
	}
}
