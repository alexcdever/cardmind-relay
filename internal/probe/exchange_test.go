package probe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
)

type failWriter struct {
	failAfter int
	written   int
}

func (w *failWriter) Write(p []byte) (int, error) {
	if w.written >= w.failAfter {
		return 0, errors.New("write failed")
	}
	n := len(p)
	if w.written+n > w.failAfter {
		n = w.failAfter - w.written
	}
	w.written += n
	return n, nil
}

type zeroWriter struct{}

func (zeroWriter) Write(p []byte) (int, error) { return 0, nil }

type shortWriter struct {
	calls int
}

func (w *shortWriter) Write(p []byte) (int, error) {
	w.calls++
	if w.calls == 1 {
		return len(p) / 2, nil
	}
	return len(p), nil
}

type oneByteWriter struct{ n int }

func (w *oneByteWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.n++
	return 1, nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("rand failed") }

func TestFrameReadWriteAndErrors(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, frameBData, []byte("payload")); err != nil {
		t.Fatal(err)
	}
	typ, payload, err := readFrame(&buf)
	if err != nil || typ != frameBData || string(payload) != "payload" {
		t.Fatalf("roundtrip typ=%d payload=%q err=%v", typ, payload, err)
	}
	buf.Reset()
	if err := writeFrame(&buf, frameDone, nil); err != nil {
		t.Fatal(err)
	}
	typ, payload, err = readFrame(&buf)
	if err != nil || typ != frameDone || len(payload) != 0 {
		t.Fatalf("empty roundtrip typ=%d payload=%q err=%v", typ, payload, err)
	}
	buf.Reset()
	if err := writeFrame(&buf, frameBData, []byte{'x'}); err != nil {
		t.Fatal(err)
	}
	typ, payload, err = readFrame(&buf)
	if err != nil || typ != frameBData || len(payload) != 1 || payload[0] != 'x' {
		t.Fatalf("one-byte roundtrip typ=%d payload=%q err=%v", typ, payload, err)
	}
	if err := writeFrame(io.Discard, frameBData, make([]byte, maxFramePayload)); err != nil {
		t.Fatalf("max-size frame write rejected: %v", err)
	}
	if err := writeFrame(io.Discard, frameBData, make([]byte, maxFramePayload+1)); err == nil {
		t.Fatal("oversize frame write accepted")
	}
	maxBuf := make([]byte, frameHeaderSize+maxFramePayload)
	maxBuf[0] = frameBData
	binary.BigEndian.PutUint32(maxBuf[1:], uint32(maxFramePayload))
	payload, err = readExpectedFrame(bytes.NewReader(maxBuf), frameBData, "missing")
	if err != nil || len(payload) != maxFramePayload {
		t.Fatalf("max-size frame read failed: len=%d err=%v", len(payload), err)
	}
	oversize := make([]byte, frameHeaderSize)
	oversize[0] = frameBData
	oversize[1], oversize[2], oversize[3], oversize[4] = 0x00, 0x10, 0x00, 0x01
	if typ, payload, err := readFrame(bytes.NewReader(oversize)); err == nil || typ != 0 || payload != nil {
		t.Fatalf("oversize frame read = %d/%v/%v", typ, payload, err)
	}
	if typ, payload, err := readFrame(bytes.NewReader([]byte{frameBData, 0, 0})); err == nil || typ != 0 || payload != nil {
		t.Fatalf("truncated header read = %d/%v/%v", typ, payload, err)
	}
	trunc := []byte{frameBData, 0, 0, 0, 5, 'a', 'b'}
	if typ, payload, err := readFrame(bytes.NewReader(trunc)); err == nil || typ != 0 || payload != nil {
		t.Fatalf("truncated payload read = %d/%v/%v", typ, payload, err)
	}
	if err := writeAll(&failWriter{failAfter: 2}, []byte("abcd")); err == nil {
		t.Fatal("fail writer accepted")
	}
	if err := writeAll(zeroWriter{}, []byte("a")); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("zero writer err = %v, want ErrShortWrite", err)
	}
	sw := &shortWriter{}
	if err := writeAll(sw, []byte("abcd")); err != nil || sw.calls != 2 {
		t.Fatalf("short writer err=%v calls=%d", err, sw.calls)
	}
	ow := &oneByteWriter{}
	if err := writeAll(ow, []byte("ab")); err != nil || ow.n != 2 {
		t.Fatalf("one byte writer err=%v calls=%d", err, ow.n)
	}
}

func TestPayloadGenerationAndValidation(t *testing.T) {
	prefixLen := len(payloadPrefix("dial"))
	if _, err := newPayload(bytes.NewReader(nil), "dial", prefixLen-1); err == nil {
		t.Fatal("payload smaller than prefix accepted")
	}
	if _, err := newPayload(errReader{}, "dial", prefixLen+1); err == nil {
		t.Fatal("failing random reader accepted")
	}
	payload, err := GeneratePayload("dial", 64)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) != 64 || !bytes.HasPrefix(payload, []byte(payloadPrefix("dial"))) {
		t.Fatalf("payload shape wrong: %q", payload)
	}
	if err := validatePayload(payload, "dial"); err != nil {
		t.Fatalf("validatePayload: %v", err)
	}
	exact, err := newPayload(bytes.NewReader(nil), "dial", prefixLen)
	if err != nil || len(exact) != prefixLen {
		t.Fatalf("exact-prefix payload = %d, %v", len(exact), err)
	}
	if err := validatePayload(exact, "dial"); err != nil {
		t.Fatalf("validatePayload exact prefix: %v", err)
	}
	if err := validatePayload(payload, "listen"); err == nil {
		t.Fatal("payload accepted for wrong role")
	}
	if err := validatePayload([]byte("short"), "dial"); err == nil {
		t.Fatal("short payload accepted")
	}
	if err := validatePayload(append([]byte("X"), payload[1:]...), "dial"); err == nil {
		t.Fatal("payload with wrong marker accepted")
	}
}

func TestReadExpectedFrameAndControlErrors(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, frameEchoB, []byte("full")); err != nil {
		t.Fatal(err)
	}
	if _, err := readExpectedFrame(bytes.NewReader(buf.Bytes()), frameAData, "expected a-data"); err == nil || !strings.Contains(err.Error(), "expected a-data") {
		t.Fatalf("wrong type error = %v", err)
	}
	if _, err := readExpectedFrame(bytes.NewReader(nil), frameAData, "expected eof"); err == nil || !strings.Contains(err.Error(), "expected eof") {
		t.Fatalf("eof error = %v", err)
	}
	buf.Reset()
	if err := writeFrame(&buf, frameConfirmed, []byte(confirmedMagic)); err != nil {
		t.Fatal(err)
	}
	if err := checkControlFrame(bytes.NewReader(buf.Bytes()), frameConfirmed, confirmedMagic, "missing"); err != nil {
		t.Fatalf("checkControlFrame valid: %v", err)
	}
	if err := checkControlFrame(bytes.NewReader(nil), frameDone, doneMagic, "done frame missing"); err == nil || !strings.Contains(err.Error(), "done frame missing") {
		t.Fatalf("checkControlFrame missing = %v", err)
	}
	buf.Reset()
	if err := writeFrame(&buf, frameDone, []byte("WRONG")); err != nil {
		t.Fatal(err)
	}
	if err := checkControlFrame(bytes.NewReader(buf.Bytes()), frameDone, doneMagic, "missing"); err == nil || !strings.Contains(err.Error(), "control frame invalid") {
		t.Fatalf("checkControlFrame wrong magic = %v", err)
	}
}

func TestVerifiedControlFrame(t *testing.T) {
	payload := makeVerified(2048, 2185)
	nB, nA, err := parseVerified(payload)
	if err != nil || nB != 2048 || nA != 2185 {
		t.Fatalf("parseVerified = %d/%d err=%v", nB, nA, err)
	}
	if nb, na, err := parseVerified(payload[:15]); err == nil || nb != 0 || na != 0 {
		t.Fatalf("short verified = %d/%d/%v", nb, na, err)
	}
	bad := append([]byte(nil), payload...)
	bad[0] = 'X'
	if nb, na, err := parseVerified(bad); err == nil || nb != 0 || na != 0 {
		t.Fatalf("bad verified magic = %d/%d/%v", nb, na, err)
	}
	if err := checkVerified(makeVerified(10, 20), 10, 20); err != nil {
		t.Fatalf("checkVerified valid: %v", err)
	}
	if err := checkVerified(makeVerified(11, 20), 10, 20); err == nil {
		t.Fatal("checkVerified accepted wrong nB")
	}
	if err := checkVerified(makeVerified(10, 21), 10, 20); err == nil {
		t.Fatal("checkVerified accepted wrong nA")
	}
	if err := checkVerified([]byte("bad"), 10, 20); err == nil {
		t.Fatal("checkVerified accepted malformed frame")
	}
}

func runPair(t *testing.T, dialSize int) (ExchangeStats, ExchangeStats, error, error) {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	type result struct {
		stats ExchangeStats
		err   error
	}
	listenCh := make(chan result, 1)
	dialCh := make(chan result, 1)
	go func() {
		stats, err := runListenerExchange(a)
		listenCh <- result{stats, err}
	}()
	go func() {
		stats, err := runDialExchange(b, dialSize)
		dialCh <- result{stats, err}
	}()
	lr := <-listenCh
	dr := <-dialCh
	return lr.stats, dr.stats, lr.err, dr.err
}

func TestExchangeBothSidesSucceed(t *testing.T) {
	lstats, dstats, lerr, derr := runPair(t, 512)
	if lerr != nil || derr != nil {
		t.Fatalf("exchange errors listen=%v dial=%v", lerr, derr)
	}
	if lstats.SentBytes != 512+payloadLengthDelta || lstats.ReceivedBytes != 512 || lstats.EchoedBytes != 512 {
		t.Fatalf("listen stats = %+v", lstats)
	}
	if dstats.SentBytes != 512 || dstats.ReceivedBytes != 512+payloadLengthDelta || dstats.EchoedBytes != 512+payloadLengthDelta {
		t.Fatalf("dial stats = %+v", dstats)
	}
}

func TestDialExchangeRejectsMisbehavingListener(t *testing.T) {
	cases := []struct {
		name string
		peer func(t *testing.T, conn net.Conn)
	}{
		{"truncated response", func(t *testing.T, conn net.Conn) {
			_, _, _ = readFrame(conn)
		}},
		{"wrong frame type", func(t *testing.T, conn net.Conn) {
			_, _, _ = readFrame(conn)
			_ = writeFrame(conn, frameEchoB, []byte("x"))
		}},
		{"bad marker", func(t *testing.T, conn net.Conn) {
			_, _, _ = readFrame(conn)
			_ = writeFrame(conn, frameAData, []byte("CARDMIND-P04-PROBE-SYNTHETIC-listen:xxx"))
			_ = writeFrame(conn, frameEchoB, []byte("x"))
		}},
		{"wrong listen length", func(t *testing.T, conn net.Conn) {
			_, bData, _ := readFrame(conn)
			_ = writeFrame(conn, frameAData, makePayloadForTest("listen", len(bData)))
			_ = writeFrame(conn, frameEchoB, bData)
		}},
		{"wrong echo frame type", func(t *testing.T, conn net.Conn) {
			_, bData, _ := readFrame(conn)
			_ = writeFrame(conn, frameAData, makePayloadForTest("listen", len(bData)+payloadLengthDelta))
			_ = writeFrame(conn, frameBData, bData)
		}},
		{"divergent echo", func(t *testing.T, conn net.Conn) {
			_, bData, _ := readFrame(conn)
			_ = writeFrame(conn, frameAData, makePayloadForTest("listen", len(bData)+payloadLengthDelta))
			bad := append([]byte(nil), bData...)
			bad[len(bad)-1] ^= 1
			_ = writeFrame(conn, frameEchoB, bad)
		}},
		{"missing confirmation", func(t *testing.T, conn net.Conn) {
			_, bData, _ := readFrame(conn)
			_ = writeFrame(conn, frameAData, makePayloadForTest("listen", len(bData)+payloadLengthDelta))
			_ = writeFrame(conn, frameEchoB, bData)
			_, _, _ = readFrame(conn)
			_, _, _ = readFrame(conn)
		}},
		{"wrong confirmation magic", func(t *testing.T, conn net.Conn) {
			_, bData, _ := readFrame(conn)
			_ = writeFrame(conn, frameAData, makePayloadForTest("listen", len(bData)+payloadLengthDelta))
			_ = writeFrame(conn, frameEchoB, bData)
			_, _, _ = readFrame(conn)
			_, _, _ = readFrame(conn)
			_ = writeFrame(conn, frameConfirmed, []byte("WRONG"))
		}},
		{"missing final ack", func(t *testing.T, conn net.Conn) {
			_, bData, _ := readFrame(conn)
			_ = writeFrame(conn, frameAData, makePayloadForTest("listen", len(bData)+payloadLengthDelta))
			_ = writeFrame(conn, frameEchoB, bData)
			_, _, _ = readFrame(conn)
			_, _, _ = readFrame(conn)
			_ = writeFrame(conn, frameConfirmed, []byte(confirmedMagic))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, s := net.Pipe()
			defer c.Close()
			defer s.Close()
			go func() {
				tc.peer(t, s)
				_ = s.Close()
			}()
			_, err := runDialExchange(c, 128)
			if err == nil {
				t.Fatalf("runDialExchange accepted %s", tc.name)
			}
		})
	}
	t.Run("write dial payload failed", func(t *testing.T) {
		c, s := net.Pipe()
		_ = s.Close()
		_, err := runDialExchange(c, 128)
		_ = c.Close()
		if err == nil || !strings.Contains(err.Error(), "write dial payload") {
			t.Fatalf("closed pipe err = %v", err)
		}
	})
}

func makePayloadForTest(role string, size int) []byte {
	p := make([]byte, size)
	copy(p, payloadPrefix(role))
	return p
}

func TestListenerExchangeRejectsMisbehavingDialer(t *testing.T) {
	cases := []struct {
		name string
		peer func(t *testing.T, conn net.Conn)
	}{
		{"truncated start", func(t *testing.T, conn net.Conn) {}},
		{"wrong start type", func(t *testing.T, conn net.Conn) {
			_ = writeFrame(conn, frameAData, makePayloadForTest("dial", 128))
		}},
		{"bad marker", func(t *testing.T, conn net.Conn) {
			_ = writeFrame(conn, frameBData, []byte("CARDMIND-P04-PROBE-SYNTHETIC-dial:xxx"))
		}},
		{"missing echo frame", func(t *testing.T, conn net.Conn) {
			_, _ = listenerPrepDone(conn)
		}},
		{"wrong echo frame type", func(t *testing.T, conn net.Conn) {
			_, _ = listenerPrepDone(conn)
			_ = writeFrame(conn, frameBData, []byte("x"))
		}},
		{"divergent echo", func(t *testing.T, conn net.Conn) {
			_, _ = listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, []byte("wrong"))
		}},
		{"missing verified", func(t *testing.T, conn net.Conn) {
			aData, _ := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
		}},
		{"wrong verified type", func(t *testing.T, conn net.Conn) {
			aData, _ := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
			_ = writeFrame(conn, frameDone, []byte(doneMagic))
		}},
		{"bad verified payload", func(t *testing.T, conn net.Conn) {
			aData, _ := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
			_ = writeFrame(conn, frameVerified, []byte("bad"))
		}},
		{"wrong verified lengths", func(t *testing.T, conn net.Conn) {
			aData, bData := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
			_ = writeFrame(conn, frameVerified, makeVerified(len(bData)+1, len(aData)))
		}},
		{"missing done", func(t *testing.T, conn net.Conn) {
			aData, bData := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
			_ = writeFrame(conn, frameVerified, makeVerified(len(bData), len(aData)))
			_, _, _ = readFrame(conn)
		}},
		{"wrong done", func(t *testing.T, conn net.Conn) {
			aData, bData := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
			_ = writeFrame(conn, frameVerified, makeVerified(len(bData), len(aData)))
			_, _, _ = readFrame(conn)
			_ = writeFrame(conn, frameDone, []byte("NOPE"))
		}},
		{"wrong done type", func(t *testing.T, conn net.Conn) {
			aData, bData := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
			_ = writeFrame(conn, frameVerified, makeVerified(len(bData), len(aData)))
			_, _, _ = readFrame(conn)
			_ = writeFrame(conn, frameConfirmed, []byte(doneMagic))
		}},
		{"missing final ack write", func(t *testing.T, conn net.Conn) {
			aData, bData := listenerPrepDone(conn)
			_ = writeFrame(conn, frameEchoA, aData)
			_ = writeFrame(conn, frameVerified, makeVerified(len(bData), len(aData)))
			_, _, _ = readFrame(conn)
			_ = writeFrame(conn, frameDone, []byte(doneMagic))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, s := net.Pipe()
			defer c.Close()
			defer s.Close()
			go func() {
				tc.peer(t, s)
				_ = s.Close()
			}()
			_, err := runListenerExchange(c)
			if err == nil {
				t.Fatalf("runListenerExchange accepted %s", tc.name)
			}
			if tc.name == "missing verified" && !strings.Contains(err.Error(), "verified frame missing") {
				t.Fatalf("missing verified error = %v", err)
			}
		})
	}
	t.Run("write listen payload failed", func(t *testing.T) {
		c, s := net.Pipe()
		go func() {
			_ = writeFrame(s, frameBData, makePayloadForTest("dial", 128))
			_ = s.Close()
		}()
		_, err := runListenerExchange(c)
		_ = c.Close()
		if err == nil || !strings.Contains(err.Error(), "write listen payload") {
			t.Fatalf("closed pipe err = %v", err)
		}
	})
	t.Run("write confirmation failed", func(t *testing.T) {
		c, s := net.Pipe()
		go func() {
			aData, bData := listenerPrepDone(s)
			_ = writeFrame(s, frameEchoA, aData)
			_ = writeFrame(s, frameVerified, makeVerified(len(bData), len(aData)))
			_ = s.Close()
		}()
		_, err := runListenerExchange(c)
		_ = c.Close()
		if err == nil || !strings.Contains(err.Error(), "write confirmation") {
			t.Fatalf("closed pipe err = %v", err)
		}
	})
}

func listenerPrepDone(conn net.Conn) ([]byte, []byte) {
	bData := makePayloadForTest("dial", 128)
	_ = writeFrame(conn, frameBData, bData)
	_, aData, _ := readFrame(conn)
	_, _, _ = readFrame(conn)
	return aData, bData
}
