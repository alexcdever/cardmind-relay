package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/record"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/proto"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/util"
	ma "github.com/multiformats/go-multiaddr"
)

const maxHopMessageSize = 1 << 16

// ReservationInfo is the validated relay reservation metadata.
type ReservationInfo struct {
	Expiration        time.Time
	VoucherExpiration time.Time
	LimitDuration     time.Duration
	LimitData         uint64
	AnnounceAddrs     []string
}

// Reserve requests a circuit v2 reservation from the explicit WSS relay and
// validates its voucher, limits and announcement addresses.
func Reserve(ctx context.Context, h host.Host, relay RelayAddr, localID peer.ID) (ReservationInfo, error) {
	stream, err := h.NewStream(network.WithNoDial(ctx, "relay connected"), relay.RelayID, proto.ProtoIDv2Hop)
	if err != nil {
		return ReservationInfo{}, errors.New("open reservation stream failed")
	}
	defer stream.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	}
	reader := util.NewDelimitedReader(stream, maxHopMessageSize)
	defer reader.Close()
	writer := util.NewDelimitedWriter(stream)
	msg := pbv2.HopMessage{Type: pbv2.HopMessage_RESERVE.Enum()}
	if err := writer.WriteMsg(&msg); err != nil {
		return ReservationInfo{}, errors.New("send reservation request failed")
	}
	var resp pbv2.HopMessage
	if err := reader.ReadMsg(&resp); err != nil {
		return ReservationInfo{}, errors.New("read reservation response failed")
	}
	if resp.GetType() != pbv2.HopMessage_STATUS || resp.GetStatus() != pbv2.Status_OK {
		return ReservationInfo{}, fmt.Errorf("relay rejected reservation with status %s", resp.GetStatus())
	}
	return ValidateReservation(resp.GetReservation(), resp.GetLimit(), relay, localID, time.Now())
}

// ValidateReservation verifies the voucher signature, fields, expiration,
// non-zero limits and announcement addresses.
func ValidateReservation(rsvp *pbv2.Reservation, limit *pbv2.Limit, relay RelayAddr, localID peer.ID, now time.Time) (ReservationInfo, error) {
	if rsvp == nil {
		return ReservationInfo{}, errors.New("reservation missing")
	}
	expireUnix := int64(rsvp.GetExpire())
	expiration := time.Unix(expireUnix, 0)
	if expireUnix <= 0 || !expiration.After(now) {
		return ReservationInfo{}, errors.New("reservation expiration invalid")
	}
	if limit == nil || limit.GetDuration() == 0 || limit.GetData() == 0 {
		return ReservationInfo{}, errors.New("reservation limits missing or zero")
	}
	if len(rsvp.GetVoucher()) == 0 {
		return ReservationInfo{}, errors.New("reservation voucher missing")
	}
	env, rec, err := record.ConsumeEnvelope(rsvp.GetVoucher(), proto.RecordDomain)
	if err != nil {
		return ReservationInfo{}, errors.New("reservation voucher invalid")
	}
	voucher, ok := rec.(*proto.ReservationVoucher)
	if !ok {
		return ReservationInfo{}, errors.New("reservation voucher type invalid")
	}
	signer, err := peer.IDFromPublicKey(env.PublicKey)
	if err != nil || signer != relay.RelayID {
		return ReservationInfo{}, errors.New("reservation voucher signer mismatch")
	}
	if voucher.Relay != relay.RelayID || voucher.Peer != localID {
		return ReservationInfo{}, errors.New("reservation voucher fields mismatch")
	}
	if !voucher.Expiration.After(now) {
		return ReservationInfo{}, errors.New("reservation voucher expired")
	}
	addrs, err := validateAnnouncement(rsvp.GetAddrs(), relay)
	if err != nil {
		return ReservationInfo{}, err
	}
	return ReservationInfo{
		Expiration:        expiration,
		VoucherExpiration: voucher.Expiration,
		LimitDuration:     time.Duration(limit.GetDuration()) * time.Second,
		LimitData:         limit.GetData(),
		AnnounceAddrs:     addrs,
	}, nil
}

func validateAnnouncement(rawAddrs [][]byte, relay RelayAddr) ([]string, error) {
	if len(rawAddrs) != 1 {
		return nil, errors.New("reservation announcement count invalid")
	}
	addr, err := ma.NewMultiaddrBytes(rawAddrs[0])
	if err != nil {
		return nil, errors.New("reservation announcement invalid")
	}
	protos := addr.Protocols()
	if len(protos) != 5 || !isAnnounceDNSProto(protos[0].Code, relay.AnnounceProtoCode) ||
		protos[1].Code != ma.P_TCP || protos[2].Code != ma.P_TLS || protos[3].Code != ma.P_WS || protos[4].Code != ma.P_P2P {
		return nil, errors.New("reservation announcement not public DNS+443+tls+ws")
	}
	host, err := addr.ValueForProtocol(protos[0].Code)
	if err != nil || validatePublicDomain(host) != nil || !equalFoldASCII(host, relay.Domain) {
		return nil, errors.New("reservation announcement domain invalid")
	}
	port, err := addr.ValueForProtocol(ma.P_TCP)
	if err != nil || port != "443" {
		return nil, errors.New("reservation announcement port invalid")
	}
	p2pRaw, err := addr.ValueForProtocol(ma.P_P2P)
	if err != nil {
		return nil, errors.New("reservation announcement relay peer invalid")
	}
	id, err := peer.Decode(p2pRaw)
	if err != nil || id != relay.RelayID {
		return nil, errors.New("reservation announcement relay peer mismatch")
	}
	return []string{addr.String()}, nil
}

func isAnnounceDNSProto(code, expected int) bool {
	return isDNSProtocol(code) && code == expected
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
