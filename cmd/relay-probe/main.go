package main

import (
	"context"
	"crypto/x509"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/alexcdever/cardmind-relay/internal/probe"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

const (
	minTimeout = time.Second
	maxTimeout = 300 * time.Second
)

func main() {
	probe.ClearProxyEnv()
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "keygen":
		return runKeygen(args[1:], stdout, stderr)
	case "listen", "dial":
		return runProbe(args[0], args[1:], stdout, stderr)
	default:
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: relay-probe <keygen|listen|dial> [flags]")
}

func runKeygen(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyPath := fs.String("key", "", "absolute path for the new identity file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || !validKeyPath(*keyPath) {
		fmt.Fprintln(stderr, "usage: relay-probe keygen -key <absolute-path>")
		return 2
	}
	id, err := identity.Init(*keyPath)
	if err != nil {
		fmt.Fprintln(stderr, "keygen:", err)
		return 1
	}
	fmt.Fprintln(stdout, id.String())
	return 0
}

type endpointArgs struct {
	role       string
	keyPath    string
	relayRaw   string
	peerRaw    string
	timeoutRaw string
	caPath     string
	bytes      int
}

func parseEndpointFlags(role string, args []string, stderr io.Writer) (endpointArgs, int) {
	fs := flag.NewFlagSet(role, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := endpointArgs{role: role}
	fs.StringVar(&out.keyPath, "key", "", "absolute path to the identity file")
	fs.StringVar(&out.relayRaw, "relay", "", "explicit WSS relay multiaddr with relay peer ID")
	fs.StringVar(&out.peerRaw, "peer", "", "expected remote peer ID")
	fs.StringVar(&out.timeoutRaw, "timeout", "", "operation timeout, e.g. 25s")
	fs.StringVar(&out.caPath, "ca", "", "optional PEM CA bundle for local tests")
	if role == "dial" {
		fs.IntVar(&out.bytes, "bytes", probe.DefaultBytes, "payload size in bytes")
	}
	if err := fs.Parse(args); err != nil {
		return out, 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "usage: relay-probe %s [flags]\n", role)
		return out, 2
	}
	return out, 0
}

type endpointValidated struct {
	id       identity.Identity
	relay    probe.RelayAddr
	peerID   peer.ID
	timeout  time.Duration
	caPool   *x509.CertPool
	bytesLen int
}

func validateEndpointArgs(a endpointArgs, stderr io.Writer) (endpointValidated, int) {
	if !validKeyPath(a.keyPath) || a.relayRaw == "" || a.peerRaw == "" || a.timeoutRaw == "" {
		fmt.Fprintf(stderr, "usage: relay-probe %s -key <path> -relay <wss-multiaddr> -peer <peer-id> -timeout <duration> [-ca <pem>]\n", a.role)
		return endpointValidated{}, 2
	}
	timeout, err := time.ParseDuration(a.timeoutRaw)
	if err != nil || timeout < minTimeout || timeout > maxTimeout {
		fmt.Fprintln(stderr, "invalid -timeout: must be between 1s and 300s")
		return endpointValidated{}, 2
	}
	if a.role == "dial" && (a.bytes < probe.MinBytes || a.bytes > probe.MaxBytes) {
		fmt.Fprintf(stderr, "invalid -bytes: must be between %d and %d\n", probe.MinBytes, probe.MaxBytes)
		return endpointValidated{}, 2
	}
	var caPool *x509.CertPool
	if a.caPath != "" {
		pool, err := probe.LoadCAPool(a.caPath)
		if err != nil {
			fmt.Fprintln(stderr, "invalid -ca:", err)
			return endpointValidated{}, 2
		}
		caPool = pool
	}
	relay, err := probe.ParseRelayAddr(a.relayRaw)
	if err != nil {
		fmt.Fprintln(stderr, "invalid -relay:", err)
		return endpointValidated{}, 2
	}
	peerID, err := peer.Decode(a.peerRaw)
	if err != nil || peerID == "" {
		fmt.Fprintln(stderr, "invalid -peer: malformed peer ID")
		return endpointValidated{}, 2
	}
	id, err := identity.Load(a.keyPath)
	if err != nil {
		fmt.Fprintln(stderr, a.role+":", err)
		return endpointValidated{}, 1
	}
	if peerID == id.ID || relay.RelayID == id.ID || relay.RelayID == peerID {
		fmt.Fprintln(stderr, "invalid peer configuration: local, remote and relay peers must differ")
		return endpointValidated{}, 2
	}
	return endpointValidated{
		id:       id,
		relay:    relay,
		peerID:   peerID,
		timeout:  timeout,
		caPool:   caPool,
		bytesLen: a.bytes,
	}, 0
}

func runProbe(role string, args []string, stdout, stderr io.Writer) int {
	parsed, code := parseEndpointFlags(role, args, stderr)
	if code != 0 {
		return code
	}
	validated, code := validateEndpointArgs(parsed, stderr)
	if code != 0 {
		return code
	}
	ctx, cancel := context.WithTimeout(context.Background(), validated.timeout)
	defer cancel()
	h, err := probe.NewHost(validated.id, validated.relay, validated.peerID, validated.caPool)
	if err != nil {
		fmt.Fprintln(stderr, role+": start host:", err)
		return 1
	}
	defer func() { _ = h.Close() }()
	relayInfo := peer.AddrInfo{ID: validated.relay.RelayID, Addrs: []ma.Multiaddr{validated.relay.Base}}
	if err := h.Connect(ctx, relayInfo); err != nil {
		fmt.Fprintln(stderr, role+": connect relay:", err)
		return 1
	}
	if role == "listen" {
		return runListen(ctx, stdout, stderr, h, validated)
	}
	outcome, err := probe.DialSession(ctx, h, validated.relay, validated.peerID, validated.bytesLen)
	if err != nil {
		fmt.Fprintln(stderr, "dial: exchange:", err)
		return 1
	}
	return emitResult(stdout, stderr, "dial", validated, outcome)
}

func runListen(ctx context.Context, stdout, stderr io.Writer, h host.Host, validated endpointValidated) int {
	streams := make(chan network.Stream, 4)
	h.SetStreamHandler(probe.ExchangeProtocol, func(s network.Stream) {
		select {
		case streams <- s:
		default:
			_ = s.Reset()
		}
	})
	relayLost, err := probe.WatchRelayDisconnect(ctx, h, validated.relay.RelayID)
	if err != nil {
		fmt.Fprintln(stderr, "listen:", err)
		return 1
	}
	info, err := probe.Reserve(ctx, h, validated.relay, validated.id.ID)
	if err != nil {
		fmt.Fprintln(stderr, "listen: reserve:", err)
		return 1
	}
	ready := probe.ReadyEvent{
		Event:                "ready",
		Role:                 "listen",
		Peer:                 validated.id.ID.String(),
		Relay:                validated.relay.RelayID.String(),
		AnnounceAddrs:        info.AnnounceAddrs,
		VoucherVerified:      true,
		LimitBytes:           info.LimitData,
		LimitDurationSeconds: uint64(info.LimitDuration / time.Second),
	}
	if err := probe.WriteJSONLine(stdout, ready); err != nil {
		fmt.Fprintln(stderr, "listen: write ready:", err)
		return 1
	}
	select {
	case stream := <-streams:
		outcome, err := probe.ListenSession(ctx, h, stream, validated.peerID)
		if err != nil {
			fmt.Fprintln(stderr, "listen: exchange:", err)
			return 1
		}
		return emitResult(stdout, stderr, "listen", validated, outcome)
	case <-relayLost:
		fmt.Fprintln(stderr, "listen: relay disconnected")
		return 1
	case <-ctx.Done():
		fmt.Fprintln(stderr, "listen: timed out waiting for dial")
		return 1
	}
}

func emitResult(stdout, stderr io.Writer, role string, validated endpointValidated, outcome probe.Outcome) int {
	result := probe.ResultEvent{
		Event:         "result",
		Role:          role,
		Peer:          validated.id.ID.String(),
		RemotePeer:    validated.peerID.String(),
		Relay:         validated.relay.RelayID.String(),
		Path:          outcome.Path,
		Limited:       outcome.Limited,
		Transport:     outcome.Transport,
		Security:      outcome.Security,
		ListenAddrs:   outcome.ListenAddrs,
		SentBytes:     outcome.SentBytes,
		ReceivedBytes: outcome.ReceivedBytes,
		EchoedBytes:   outcome.EchoedBytes,
		Verified:      outcome.Verified,
	}
	if err := probe.WriteJSONLine(stdout, result); err != nil {
		fmt.Fprintln(stderr, role+": write result:", err)
		return 1
	}
	fmt.Fprintf(stderr, "%s: path=%s limited=%t verified=%t\n", role, outcome.Path, outcome.Limited, outcome.Verified)
	return 0
}

func validKeyPath(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && path != string(filepath.Separator)
}
