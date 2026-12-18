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
	frameFinalAck
)

const (
	verifiedMagic  = "VERIFIED"
	confirmedMagic = "CONFIRMED"
	doneMagic      = "DONE"
	finalAckMagic  = "ACKNOWLEDGED"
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
	return writeAll(w, payload)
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
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, errors.New("read frame payload failed")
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

func readExpectedFrame(r io.Reader, want byte, missing string) ([]byte, error) {
	typ, payload, err := readFrame(r)
	if err != nil || typ != want {
		return nil, errors.New(missing)
	}
	return payload, nil
}

func writeExpectedFrame(w io.Writer, typ byte, payload []byte, failure string) error {
	if err := writeFrame(w, typ, payload); err != nil {
		return errors.New(failure)
	}
	return nil
}

func checkEcho(echo, original []byte) error {
	if !bytes.Equal(echo, original) {
		return errors.New("echo mismatch")
	}
	return nil
}

func checkVerified(payload []byte, nB, nA int) error {
	vb, va, err := parseVerified(payload)
	if err != nil || vb != nB || va != nA {
		return errors.New("verified lengths mismatch")
	}
	return nil
}

func listenerReceivePayload(rw io.ReadWriter) ([]byte, []byte, error) {
	payloadB, err := readExpectedFrame(rw, frameBData, "dial payload frame missing")
	if err != nil {
		return nil, nil, err
	}
	if err := validatePayload(payloadB, "dial"); err != nil {
		return nil, nil, err
	}
	payloadA, err := newPayload(rand.Reader, "listen", len(payloadB)+payloadLengthDelta)
	if err != nil {
		return nil, nil, err
	}
	if err := writeExpectedFrame(rw, frameAData, payloadA, "write listen payload failed"); err != nil {
		return nil, nil, err
	}
	if err := writeExpectedFrame(rw, frameEchoB, payloadB, "write echo failed"); err != nil {
		return nil, nil, err
	}
	return payloadB, payloadA, nil
}

func listenerVerifyDialer(rw io.ReadWriter, payloadB, payloadA []byte) error {
	echoA, err := readExpectedFrame(rw, frameEchoA, "echo frame missing")
	if err != nil {
		return err
	}
	if err := checkEcho(echoA, payloadA); err != nil {
		return err
	}
	verified, err := readExpectedFrame(rw, frameVerified, "verified frame missing")
	if err != nil {
		return err
	}
	return checkVerified(verified, len(payloadB), len(payloadA))
}

func checkControlFrame(r io.Reader, wantType byte, wantMagic, missing string) error {
	payload, err := readExpectedFrame(r, wantType, missing)
	if err != nil {
		return err
	}
	if string(payload) != wantMagic {
		return errors.New("control frame invalid")
	}
	return nil
}

func runListenerExchange(rw io.ReadWriter) (ExchangeStats, error) {
	payloadB, payloadA, err := listenerReceivePayload(rw)
	if err != nil {
		return ExchangeStats{}, err
	}
	if err := listenerVerifyDialer(rw, payloadB, payloadA); err != nil {
		return ExchangeStats{}, err
	}
	if err := writeExpectedFrame(rw, frameConfirmed, []byte(confirmedMagic), "write confirmation failed"); err != nil {
		return ExchangeStats{}, err
	}
	if err := checkControlFrame(rw, frameDone, doneMagic, "done frame missing"); err != nil {
		return ExchangeStats{}, err
	}
	if err := writeExpectedFrame(rw, frameFinalAck, []byte(finalAckMagic), "write final ack failed"); err != nil {
		return ExchangeStats{}, err
	}
	nB, nA := len(payloadB), len(payloadA)
	return ExchangeStats{SentBytes: nA, ReceivedBytes: nB, EchoedBytes: nB}, nil
}

func dialSendPayload(rw io.ReadWriter, size int) ([]byte, error) {
	payloadB, err := GeneratePayload("dial", size)
	if err != nil {
		return nil, err
	}
	if err := writeExpectedFrame(rw, frameBData, payloadB, "write dial payload failed"); err != nil {
		return nil, err
	}
	return payloadB, nil
}

func dialReceiveAndEcho(rw io.ReadWriter, payloadB []byte) ([]byte, error) {
	payloadA, err := readExpectedFrame(rw, frameAData, "listen payload frame missing")
	if err != nil {
		return nil, err
	}
	if err := validatePayload(payloadA, "listen"); err != nil {
		return nil, err
	}
	if len(payloadA) != len(payloadB)+payloadLengthDelta {
		return nil, errors.New("listen payload length mismatch")
	}
	echoB, err := readExpectedFrame(rw, frameEchoB, "echo frame missing")
	if err != nil {
		return nil, err
	}
	if err := checkEcho(echoB, payloadB); err != nil {
		return nil, err
	}
	if err := writeExpectedFrame(rw, frameEchoA, payloadA, "write echo failed"); err != nil {
		return nil, err
	}
	if err := writeExpectedFrame(rw, frameVerified, makeVerified(len(payloadB), len(payloadA)), "write verified failed"); err != nil {
		return nil, err
	}
	return payloadA, nil
}

func runDialExchange(rw io.ReadWriter, size int) (ExchangeStats, error) {
	payloadB, err := dialSendPayload(rw, size)
	if err != nil {
		return ExchangeStats{}, err
	}
	payloadA, err := dialReceiveAndEcho(rw, payloadB)
	if err != nil {
		return ExchangeStats{}, err
	}
	if err := checkControlFrame(rw, frameConfirmed, confirmedMagic, "confirmation missing"); err != nil {
		return ExchangeStats{}, err
	}
	if err := writeExpectedFrame(rw, frameDone, []byte(doneMagic), "write done failed"); err != nil {
		return ExchangeStats{}, err
	}
	if err := checkControlFrame(rw, frameFinalAck, finalAckMagic, "final ack missing"); err != nil {
		return ExchangeStats{}, err
	}
	nB, nA := len(payloadB), len(payloadA)
	return ExchangeStats{SentBytes: nB, ReceivedBytes: nA, EchoedBytes: nA}, nil
}
