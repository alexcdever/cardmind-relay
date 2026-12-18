package probe

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

func TestValidateExchangeConn(t *testing.T) {
	expected := mustPeer(t, testPeerID(t))
	other := mustPeer(t, testPeerID(t))
	base := connInfo{
		remotePeer:         expected,
		expected:           expected,
		limited:            true,
		remoteAddr:         "/ip4/127.0.0.1/tcp/1/ws/p2p/" + expected.String() + "/p2p-circuit",
		connStateTransport: "p2p-circuit",
		connStateSecurity:  "/noise",
	}
	cases := []struct {
		name    string
		mutate  func(info *connInfo)
		inbound bool
		wantErr bool
	}{
		{"inbound valid circuit", func(info *connInfo) {}, true, false},
		{"inbound valid upstream tcp transport", func(info *connInfo) { info.connStateTransport = "tcp" }, true, false},
		{"inbound empty transport", func(info *connInfo) { info.connStateTransport = "" }, true, true},
		{"inbound wrong transport", func(info *connInfo) { info.connStateTransport = "ws" }, true, true},
		{"inbound wrong security", func(info *connInfo) { info.connStateSecurity = "/tls" }, true, true},
		{"inbound empty security", func(info *connInfo) { info.connStateSecurity = "" }, true, true},
		{"outbound valid noise", func(info *connInfo) {}, false, false},
		{"outbound valid empty security", func(info *connInfo) { info.connStateSecurity = "" }, false, false},
		{"outbound wrong security", func(info *connInfo) { info.connStateSecurity = "/tls" }, false, true},
		{"outbound tcp transport", func(info *connInfo) { info.connStateTransport = "tcp" }, false, true},
		{"outbound empty transport", func(info *connInfo) { info.connStateTransport = "" }, false, true},
		{"wrong remote peer", func(info *connInfo) { info.remotePeer = other }, false, true},
		{"not limited", func(info *connInfo) { info.limited = false }, false, true},
		{"not circuit path", func(info *connInfo) { info.remoteAddr = "/ip4/127.0.0.1/tcp/1/ws" }, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := base
			tc.mutate(&info)
			conn, err := validateExchangeConn(info, tc.inbound)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("validateExchangeConn accepted %s", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("validateExchangeConn rejected valid %s: %v", tc.name, err)
			}
			if conn.logicalTransport != "p2p-circuit" || conn.logicalSecurity != "/noise" {
				t.Fatalf("logical transport/security = %q/%q", conn.logicalTransport, conn.logicalSecurity)
			}
			if conn.connStateTransport != info.connStateTransport || conn.connStateSecurity != info.connStateSecurity {
				t.Fatalf("raw conn state = %q/%q, want %q/%q", conn.connStateTransport, conn.connStateSecurity, info.connStateTransport, info.connStateSecurity)
			}
		})
	}
	_ = peer.ID("")
}

type fakeDialNetwork struct {
	network.Network
	conns []network.Conn
}

func (n fakeDialNetwork) ConnsToPeer(peer.ID) []network.Conn { return n.conns }

type fakeDialHost struct {
	host.Host
	net network.Network
}

func (h fakeDialHost) Network() network.Network { return h.net }

func TestValidateDialConnectionErrors(t *testing.T) {
	expected := mustPeer(t, testPeerID(t))
	t.Run("unexpected connection count", func(t *testing.T) {
		h := fakeDialHost{net: fakeDialNetwork{}}
		if _, err := validateDialConnection(h, expected); err == nil || !strings.Contains(err.Error(), "unexpected relayed connection count") {
			t.Fatalf("validateDialConnection count err = %v", err)
		}
	})
	t.Run("invalid connection state", func(t *testing.T) {
		h := fakeDialHost{net: fakeDialNetwork{conns: []network.Conn{fakeBadConn{}}}}
		if _, err := validateDialConnection(h, expected); err == nil || !strings.Contains(err.Error(), "remote peer mismatch") {
			t.Fatalf("validateDialConnection state err = %v", err)
		}
	})
}

type fakeSessionStream struct {
	network.Stream
	conn          net.Conn
	reader        io.Reader
	writer        io.Writer
	netConn       network.Conn
	reset         bool
	closed        bool
	deadlineSet   bool
	failIO        bool
	closeWriteErr error
}

func (s *fakeSessionStream) Conn() network.Conn { return s.netConn }

func (s *fakeSessionStream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, errors.New("zero-length read")
	}
	if s.failIO {
		return 0, errors.New("read failed")
	}
	if s.reader != nil {
		return s.reader.Read(p)
	}
	return s.conn.Read(p)
}

func (s *fakeSessionStream) Write(p []byte) (int, error) {
	if s.failIO {
		return 0, errors.New("write failed")
	}
	if s.writer != nil {
		return s.writer.Write(p)
	}
	return s.conn.Write(p)
}

func (s *fakeSessionStream) SetDeadline(t time.Time) error {
	s.deadlineSet = true
	if s.conn != nil {
		return s.conn.SetDeadline(t)
	}
	return nil
}

func (s *fakeSessionStream) CloseWrite() error {
	if s.closeWriteErr != nil {
		return s.closeWriteErr
	}
	if s.conn != nil {
		if cw, ok := s.conn.(interface{ CloseWrite() error }); ok {
			return cw.CloseWrite()
		}
		return s.conn.Close()
	}
	return nil
}

func (s *fakeSessionStream) Close() error {
	s.closed = true
	if s.conn != nil {
		return s.conn.Close()
	}
	return nil
}

func (s *fakeSessionStream) Reset() error {
	s.reset = true
	if s.conn != nil {
		return s.conn.Close()
	}
	return nil
}

type fakeSessionHost struct {
	host.Host
	stream network.Stream
	err    error
}

func (h *fakeSessionHost) NewStream(context.Context, peer.ID, ...protocol.ID) (network.Stream, error) {
	if h.err != nil {
		return nil, h.err
	}
	return h.stream, nil
}

type stepReader struct {
	steps []struct {
		data string
		err  error
	}
	idx int
}

func (r *stepReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, errors.New("zero buffer")
	}
	if r.idx >= len(r.steps) {
		return 0, io.EOF
	}
	st := r.steps[r.idx]
	r.idx++
	if st.err != nil {
		return 0, st.err
	}
	n := copy(p, st.data)
	return n, nil
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestFinishStreamHelpers(t *testing.T) {
	t.Run("listener clean eof after zero progress", func(t *testing.T) {
		stream := &fakeSessionStream{reader: &stepReader{steps: []struct {
			data string
			err  error
		}{{data: ""}}}}
		if err := finishListenerStream(stream); err != nil {
			t.Fatalf("finishListenerStream: %v", err)
		}
	})
	t.Run("listener trailing data", func(t *testing.T) {
		stream := &fakeSessionStream{reader: &stepReader{steps: []struct {
			data string
			err  error
		}{{data: "x"}}}}
		if err := finishListenerStream(stream); err == nil || !strings.Contains(err.Error(), "trailing data") {
			t.Fatalf("listener trailing err = %v", err)
		}
	})
	t.Run("listener non eof error", func(t *testing.T) {
		stream := &fakeSessionStream{reader: &stepReader{steps: []struct {
			data string
			err  error
		}{{err: errors.New("reset")}}}}
		if err := finishListenerStream(stream); err == nil || !strings.Contains(err.Error(), "cleanly") {
			t.Fatalf("listener error = %v", err)
		}
	})
	t.Run("dialer clean close after eof", func(t *testing.T) {
		stream := &fakeSessionStream{reader: &stepReader{steps: []struct {
			data string
			err  error
		}{{data: ""}, {err: io.EOF}}}}
		if err := finishDialStream(stream); err != nil {
			t.Fatalf("finishDialStream: %v", err)
		}
	})
	t.Run("dialer close write failure", func(t *testing.T) {
		stream := &fakeSessionStream{closeWriteErr: errors.New("close failed")}
		if err := finishDialStream(stream); err == nil || !strings.Contains(err.Error(), "close write") {
			t.Fatalf("close write err = %v", err)
		}
	})
	t.Run("dialer timeout error", func(t *testing.T) {
		stream := &fakeSessionStream{reader: &stepReader{steps: []struct {
			data string
			err  error
		}{{err: timeoutErr{}}}}}
		if err := finishDialStream(stream); err == nil || !strings.Contains(err.Error(), "did not close") {
			t.Fatalf("timeout err = %v", err)
		}
	})
	t.Run("dialer trailing data", func(t *testing.T) {
		stream := &fakeSessionStream{reader: &stepReader{steps: []struct {
			data string
			err  error
		}{{data: "x"}}}}
		if err := finishDialStream(stream); err == nil || !strings.Contains(err.Error(), "trailing data") {
			t.Fatalf("trailing err = %v", err)
		}
	})
}

func TestDialExchangeStreamSuccessAndErrors(t *testing.T) {
	expected := mustPeer(t, testPeerID(t))

	t.Run("open stream error", func(t *testing.T) {
		h := &fakeSessionHost{err: errors.New("no stream")}
		_, err := dialExchangeStream(context.Background(), h, expected, 128)
		if err == nil || !strings.Contains(err.Error(), "open exchange stream") {
			t.Fatalf("open stream err = %v", err)
		}
	})
	t.Run("exchange error resets stream", func(t *testing.T) {
		stream := &fakeSessionStream{failIO: true}
		h := &fakeSessionHost{stream: stream}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := dialExchangeStream(ctx, h, expected, 128); err == nil {
			t.Fatal("dialExchangeStream accepted failed stream")
		}
		if !stream.reset || !stream.deadlineSet || stream.closed {
			t.Fatalf("stream reset=%v deadline=%v closed=%v", stream.reset, stream.deadlineSet, stream.closed)
		}
	})
	t.Run("exchange success closes stream", func(t *testing.T) {
		local, remote := net.Pipe()
		defer remote.Close()
		listenStream := &fakeSessionStream{conn: remote, deadlineSet: false}
		dialStream := &fakeSessionStream{conn: local}
		dialHost := &fakeSessionHost{stream: dialStream}
		go func() {
			_, _ = runListenerExchange(listenStream)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		stats, err := dialExchangeStream(ctx, dialHost, expected, 128)
		if err != nil {
			t.Fatalf("dialExchangeStream success: %v", err)
		}
		if stats.SentBytes != 128 || stats.ReceivedBytes != 128+payloadLengthDelta {
			t.Fatalf("stats = %+v", stats)
		}
		if dialStream.reset || !dialStream.closed || !dialStream.deadlineSet {
			t.Fatalf("stream reset=%v closed=%v deadline=%v", dialStream.reset, dialStream.closed, dialStream.deadlineSet)
		}
	})
}
