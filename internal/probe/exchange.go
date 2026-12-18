package probe

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"github.com/libp2p/go-libp2p/core/protocol"
)

// ExchangeProtocol is the probe's synthetic exchange protocol ID.
const ExchangeProtocol = protocol.ID("/cardmind/p04/probe/1.0.0")

// SyntheticMarker prefixes every generated synthetic payload.
const SyntheticMarker = "CARDMIND-P04-PROBE-SYNTHETIC"

const (
	payloadLengthDelta = 137
	frameHeaderSize    = 5
	maxFramePayload    = 1 << 20
)

const (
	frameBData byte = 1 + iota
	frameAData
	frameEchoB
	frameEchoA
	frameVerified
	frameConfirmed
	frameDone
)

const (
	verifiedMagic  = "VERIFIED"
	confirmedMagic = "CONFIRMED"
	doneMagic      = "DONE"
)

// ExchangeStats are payload byte counts for one probe side.
type ExchangeStats struct {
	SentBytes     int
	ReceivedBytes int
	EchoedBytes   int
}

func payloadPrefix(role string) string {
	return SyntheticMarker + role + ":"
}

func newPayload(r io.Reader, role string, size int) ([]byte, error) {
	prefix := payloadPrefix(role)
	if size < len(prefix) {
		return nil, errors.New("payload size too small")
	}
	buf := make([]byte, size)
	copy(buf, prefix)
	if _, err := io.ReadFull(r, buf[len(prefix):]); err != nil {
		return nil, errors.New("generate payload random bytes failed")
	}
	return buf, nil
}

// GeneratePayload creates a synthetic random payload with a known marker.
func GeneratePayload(role string, size int) ([]byte, error) {
	return newPayload(rand.Reader, role, size)
}

func validatePayload(payload []byte, role string) error {
	prefix := payloadPrefix(role)
	if len(payload) < len(prefix) || !bytes.HasPrefix(payload, []byte(prefix)) {
		return errors.New("payload marker invalid")
	}
	return nil
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func writeFrame(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > maxFramePayload {
		return errors.New("frame too large")
	}
	var head [frameHeaderSize]byte
	head[0] = typ
	binary.BigEndian.PutUint32(head[1:], uint32(len(payload)))
	if err := writeAll(w, head[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		return writeAll(w, payload)
	}
	return nil
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var head [frameHeaderSize]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, errors.New("read frame header failed")
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxFramePayload {
		return 0, nil, errors.New("frame too large")
	}
	payload := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, errors.New("read frame payload failed")
		}
	}
	return head[0], payload, nil
}

func makeVerified(nB, nA int) []byte {
	out := make([]byte, 16)
	copy(out, verifiedMagic)
	binary.BigEndian.PutUint32(out[8:12], uint32(nB))
	binary.BigEndian.PutUint32(out[12:16], uint32(nA))
	return out
}

func parseVerified(payload []byte) (int, int, error) {
	if len(payload) != 16 || string(payload[:8]) != verifiedMagic {
		return 0, 0, errors.New("verified control frame invalid")
	}
	return int(binary.BigEndian.Uint32(payload[8:12])), int(binary.BigEndian.Uint32(payload[12:16])), nil
}

func runListenerExchange(rw io.ReadWriter) (ExchangeStats, error) {
	typ, payloadB, err := readFrame(rw)
	if err != nil || typ != frameBData {
		return ExchangeStats{}, errors.New("dial payload frame missing")
	}
	if err := validatePayload(payloadB, "dial"); err != nil {
		return ExchangeStats{}, err
	}
	nB := len(payloadB)
	payloadA, err := newPayload(rand.Reader, "listen", nB+payloadLengthDelta)
	if err != nil {
		return ExchangeStats{}, err
	}
	nA := len(payloadA)
	if err := writeFrame(rw, frameAData, payloadA); err != nil {
		return ExchangeStats{}, errors.New("write listen payload failed")
	}
	if err := writeFrame(rw, frameEchoB, payloadB); err != nil {
		return ExchangeStats{}, errors.New("write echo failed")
	}
	typ, echoA, err := readFrame(rw)
	if err != nil || typ != frameEchoA {
		return ExchangeStats{}, errors.New("echo frame missing")
	}
	if !bytes.Equal(echoA, payloadA) {
		return ExchangeStats{}, errors.New("echo mismatch")
	}
	typ, verified, err := readFrame(rw)
	if err != nil || typ != frameVerified {
		return ExchangeStats{}, errors.New("verified frame missing")
	}
	vb, va, err := parseVerified(verified)
	if err != nil || vb != nB || va != nA {
		return ExchangeStats{}, errors.New("verified lengths mismatch")
	}
	if err := writeFrame(rw, frameConfirmed, []byte(confirmedMagic)); err != nil {
		return ExchangeStats{}, errors.New("write confirmation failed")
	}
	typ, done, err := readFrame(rw)
	if err != nil || typ != frameDone || string(done) != doneMagic {
		return ExchangeStats{}, errors.New("done frame missing")
	}
	return ExchangeStats{SentBytes: nA, ReceivedBytes: nB, EchoedBytes: nB}, nil
}

func runDialExchange(rw io.ReadWriter, size int) (ExchangeStats, error) {
	payloadB, err := GeneratePayload("dial", size)
	if err != nil {
		return ExchangeStats{}, err
	}
	nB := len(payloadB)
	if err := writeFrame(rw, frameBData, payloadB); err != nil {
		return ExchangeStats{}, errors.New("write dial payload failed")
	}
	typ, payloadA, err := readFrame(rw)
	if err != nil || typ != frameAData {
		return ExchangeStats{}, errors.New("listen payload frame missing")
	}
	if err := validatePayload(payloadA, "listen"); err != nil {
		return ExchangeStats{}, err
	}
	nA := len(payloadA)
	if nA != nB+payloadLengthDelta {
		return ExchangeStats{}, errors.New("listen payload length mismatch")
	}
	typ, echoB, err := readFrame(rw)
	if err != nil || typ != frameEchoB {
		return ExchangeStats{}, errors.New("echo frame missing")
	}
	if !bytes.Equal(echoB, payloadB) {
		return ExchangeStats{}, errors.New("echo mismatch")
	}
	if err := writeFrame(rw, frameEchoA, payloadA); err != nil {
		return ExchangeStats{}, errors.New("write echo failed")
	}
	if err := writeFrame(rw, frameVerified, makeVerified(nB, nA)); err != nil {
		return ExchangeStats{}, errors.New("write verified failed")
	}
	typ, confirmed, err := readFrame(rw)
	if err != nil || typ != frameConfirmed || string(confirmed) != confirmedMagic {
		return ExchangeStats{}, errors.New("confirmation missing")
	}
	if err := writeFrame(rw, frameDone, []byte(doneMagic)); err != nil {
		return ExchangeStats{}, errors.New("write done failed")
	}
	return ExchangeStats{SentBytes: nB, ReceivedBytes: nA, EchoedBytes: nA}, nil
}
