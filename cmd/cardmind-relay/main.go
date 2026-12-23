package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/alexcdever/cardmind-relay/internal/relay"
	"github.com/alexcdever/cardmind-relay/internal/session"
)

const signalChannelSize = 1

func main() {
	os.Exit(run(cliArgs(), os.Stdout, os.Stderr))
}

func cliArgs() []string {
	return os.Args[1:]
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: cardmind-relay <init|serve> [flags]")
		return 2
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stdout, stderr)
	case "serve":
		return runServe(args[1:], stdout, stderr)
	default:
		fmt.Fprintln(stderr, "usage: cardmind-relay <init|serve> [flags]")
		return 2
	}
}

func runInit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyPath := fs.String("key", "", "absolute path for the new identity file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || *keyPath == "" {
		fmt.Fprintln(stderr, "usage: cardmind-relay init -key <absolute-path>")
		return 2
	}
	id, err := identity.Init(*keyPath)
	if err != nil {
		fmt.Fprintln(stderr, "init:", err)
		return 1
	}
	fmt.Fprintln(stdout, id.String())
	return 0
}

func runServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "absolute path to the relay configuration")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || *configPath == "" {
		fmt.Fprintln(stderr, "usage: cardmind-relay serve -config <absolute-path>")
		return 2
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	sessionCfg, err := session.LoadConfig(os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	id, err := identity.Load(cfg.KeyFile)
	if err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	sigCh := make(chan os.Signal, signalChannelSize)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)
	svc := relay.New(cfg, id, relay.WithSessionConfig(sessionCfg))
	if err := svc.Start(); err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	defer func() { _ = svc.Close() }()
	fmt.Fprintf(stdout, "peer_id=%s\n", id.ID)
	<-sigCh
	return 0
}
