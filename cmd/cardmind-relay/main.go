package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/alexcdever/cardmind-relay/internal/identity"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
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

type minimalConfig struct {
	KeyFile string `json:"key_file"`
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
	cfg, err := loadMinimalConfig(*configPath)
	if err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	id, err := identity.Load(cfg.KeyFile)
	if err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	fmt.Fprintf(stdout, "peer_id=%s\n", id.ID)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)
	<-sigCh
	return 0
}

func loadMinimalConfig(configPath string) (minimalConfig, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return minimalConfig{}, fmt.Errorf("read config: %w", err)
	}
	var cfg minimalConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return minimalConfig{}, errors.New("invalid config JSON")
	}
	if cfg.KeyFile == "" {
		return minimalConfig{}, errors.New("missing key_file")
	}
	return cfg, nil
}
