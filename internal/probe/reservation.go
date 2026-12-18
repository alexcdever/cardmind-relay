package probe

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	stream, err := openReserveStream(ctx, h, relay)
	if err != nil {
		return ReservationInfo{}, err
	}
	defer stream.Close()
	resp, err := reserveHandshake(ctx, stream)
	if err != nil {
		return ReservationInfo{}, err
	}
	return ValidateReservation(resp.GetReservation(), resp.GetLimit(), relay, localID, time.Now())
}

func openReserveStream(ctx context.Context, h host.Host, relay RelayAddr) (network.Stream, error) {
	stream, err := h.NewStream(network.WithNoDial(ctx, "relay connected"), relay.RelayID, proto.ProtoIDv2Hop)
	if err != nil {
		return nil, errors.New("open reservation stream failed")
	}
	return stream, nil
}

func reserveHandshake(ctx context.Context, stream network.Stream) (*pbv2.HopMessage, error) {
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	}
	reader := util.NewDelimitedReader(stream, maxHopMessageSize)
	defer reader.Close()
	writer := util.NewDelimitedWriter(stream)
	msg := pbv2.HopMessage{Type: pbv2.HopMessage_RESERVE.Enum()}
	if err := writer.WriteMsg(&msg); err != nil {
		return nil, errors.New("send reservation request failed")
	}
	var resp pbv2.HopMessage
	if err := reader.ReadMsg(&resp); err != nil {
		return nil, errors.New("read reservation response failed")
	}
	if resp.GetType() != pbv2.HopMessage_STATUS {
		return nil, errors.New("relay reservation response is not a status message")
	}
	if resp.GetStatus() != pbv2.Status_OK {
		return nil, fmt.Errorf("relay rejected reservation with status %s", resp.GetStatus())
	}
	return &resp, nil
}

// ValidateReservation verifies the voucher signature, fields, expiration,
// non-zero limits and announcement addresses.
func ValidateReservation(rsvp *pbv2.Reservation, limit *pbv2.Limit, relay RelayAddr, localID peer.ID, now time.Time) (ReservationInfo, error) {
	if rsvp == nil {
		return ReservationInfo{}, errors.New("reservation missing")
	}
	expiration, err := validateReservationExpiry(rsvp, now)
	if err != nil {
		return ReservationInfo{}, err
	}
	limitDuration, limitData, err := validateReservationLimits(limit)
	if err != nil {
		return ReservationInfo{}, err
	}
	voucherExpiration, err := validateReservationVoucher(rsvp.GetVoucher(), relay, localID, now)
	if err != nil {
		return ReservationInfo{}, err
	}
	addrs, err := validateAnnouncement(rsvp.GetAddrs(), relay)
	if err != nil {
		return ReservationInfo{}, err
	}
	return ReservationInfo{
		Expiration:        expiration,
		VoucherExpiration: voucherExpiration,
		LimitDuration:     limitDuration,
		LimitData:         limitData,
		AnnounceAddrs:     addrs,
	}, nil
}

func validateReservationExpiry(rsvp *pbv2.Reservation, now time.Time) (time.Time, error) {
	expireUnix := int64(rsvp.GetExpire())
	expiration := time.Unix(expireUnix, 0)
	if expireUnix <= 0 || !expiration.After(now) {
		return time.Time{}, errors.New("reservation expiration invalid")
	}
	return expiration, nil
}

func validateReservationLimits(limit *pbv2.Limit) (time.Duration, uint64, error) {
	if limit == nil || limit.GetDuration() == 0 || limit.GetData() == 0 {
		return 0, 0, errors.New("reservation limits missing or zero")
	}
	return time.Duration(limit.GetDuration()) * time.Second, limit.GetData(), nil
}

func validateReservationVoucher(raw []byte, relay RelayAddr, localID peer.ID, now time.Time) (time.Time, error) {
	if len(raw) == 0 {
		return time.Time{}, errors.New("reservation voucher missing")
	}
	env, rec, err := record.ConsumeEnvelope(raw, proto.RecordDomain)
	if err != nil {
		return time.Time{}, errors.New("reservation voucher invalid")
	}
	voucher, ok := rec.(*proto.ReservationVoucher)
	if !ok {
		return time.Time{}, errors.New("reservation voucher type invalid")
	}
	if err := validateVoucherSigner(env, relay.RelayID); err != nil {
		return time.Time{}, err
	}
	if err := validateVoucherFields(voucher, relay.RelayID, localID); err != nil {
		return time.Time{}, err
	}
	if !voucher.Expiration.After(now) {
		return time.Time{}, errors.New("reservation voucher expired")
	}
	return voucher.Expiration, nil
}

func validateVoucherSigner(env *record.Envelope, relayID peer.ID) error {
	signer, err := peer.IDFromPublicKey(env.PublicKey)
	if err != nil || signer != relayID {
		return errors.New("reservation voucher signer mismatch")
	}
	return nil
}

func validateVoucherFields(voucher *proto.ReservationVoucher, relayID, localID peer.ID) error {
	if voucher.Relay != relayID || voucher.Peer != localID {
		return errors.New("reservation voucher fields mismatch")
	}
	return nil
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
	if !validAnnouncementLayout(protos, relay) {
		return nil, errors.New("reservation announcement not public DNS+443+tls+ws")
	}
	if err := validateAnnouncementHost(addr, protos[0].Code, relay); err != nil {
		return nil, err
	}
	if err := validateAnnouncementPort(addr); err != nil {
		return nil, err
	}
	if err := validateAnnouncementPeer(addr, relay); err != nil {
		return nil, err
	}
	return []string{addr.String()}, nil
}

func validAnnouncementLayout(protos []ma.Protocol, relay RelayAddr) bool {
	return len(protos) == 5 && isAnnounceDNSProto(protos[0].Code, relay.AnnounceProtoCode) &&
		protos[1].Code == ma.P_TCP && protos[2].Code == ma.P_TLS && protos[3].Code == ma.P_WS && protos[4].Code == ma.P_P2P
}

func validateAnnouncementHost(addr ma.Multiaddr, hostProto int, relay RelayAddr) error {
	host, err := addr.ValueForProtocol(hostProto)
	if err != nil {
		return errors.New("reservation announcement domain invalid")
	}
	if validatePublicDomain(host) != nil {
		return errors.New("reservation announcement domain invalid")
	}
	if !strings.EqualFold(host, relay.Domain) {
		return errors.New("reservation announcement domain invalid")
	}
	return nil
}

func validateAnnouncementPort(addr ma.Multiaddr) error {
	port, err := addr.ValueForProtocol(ma.P_TCP)
	if err != nil || port != "443" {
		return errors.New("reservation announcement port invalid")
	}
	return nil
}

func validateAnnouncementPeer(addr ma.Multiaddr, relay RelayAddr) error {
	p2pRaw, err := addr.ValueForProtocol(ma.P_P2P)
	if err != nil {
		return errors.New("reservation announcement relay peer invalid")
	}
	id, err := peer.Decode(p2pRaw)
	if err != nil || id != relay.RelayID {
		return errors.New("reservation announcement relay peer mismatch")
	}
	return nil
}

func isAnnounceDNSProto(code, expected int) bool {
	return isDNSProtocol(code) && code == expected
}
