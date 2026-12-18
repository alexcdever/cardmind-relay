package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/alexcdever/cardmind-relay/internal/probe"
)

func main() {
	probe.ClearProxyEnv()
	os.Exit(run(cliArgs(), os.Stdout, os.Stderr))
}

func cliArgs() []string {
	return os.Args[1:]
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

func parseKeygenArgs(args []string, stderr io.Writer) (string, int) {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyPath := fs.String("key", "", "absolute path for the new identity file")
	if err := fs.Parse(args); err != nil {
		return "", 2
	}
	if fs.NArg() != 0 || !probe.ValidKeyPath(*keyPath) {
		fmt.Fprintln(stderr, "usage: relay-probe keygen -key <absolute-path>")
		return "", 2
	}
	return *keyPath, 0
}

func runKeygen(args []string, stdout, stderr io.Writer) int {
	keyPath, code := parseKeygenArgs(args, stderr)
	if code != 0 {
		return code
	}
	id, err := identity.Init(keyPath)
	if err != nil {
		fmt.Fprintln(stderr, "keygen:", err)
		return 1
	}
	fmt.Fprintln(stdout, id.String())
	return 0
}

func parseEndpointFlags(role string, args []string, stderr io.Writer) (probe.EndpointArgs, int) {
	fs := flag.NewFlagSet(role, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := probe.EndpointArgs{Role: role}
	fs.StringVar(&out.KeyPath, "key", "", "absolute path to the identity file")
	fs.StringVar(&out.RelayRaw, "relay", "", "explicit WSS relay multiaddr with relay peer ID")
	fs.StringVar(&out.PeerRaw, "peer", "", "expected remote peer ID")
	fs.StringVar(&out.TimeoutRaw, "timeout", "", "operation timeout, e.g. 25s")
	fs.StringVar(&out.CAPath, "ca", "", "optional PEM CA bundle for local tests")
	if role == "dial" {
		fs.IntVar(&out.Bytes, "bytes", probe.DefaultBytes, "payload size in bytes")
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

func runProbe(role string, args []string, stdout, stderr io.Writer) int {
	raw, code := parseEndpointFlags(role, args, stderr)
	if code != 0 {
		return code
	}
	cfg, cliErr := probe.ValidateEndpoint(raw)
	if cliErr != nil {
		fmt.Fprintln(stderr, cliErr.Message)
		return cliErr.Code
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
	defer cancel()
	return probe.Execute(ctx, cfg, stdout, stderr)
}
