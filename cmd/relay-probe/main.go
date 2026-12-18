package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/alexcdever/cardmind-relay/internal/identity"
)

func main() {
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

func validKeyPath(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && path != string(filepath.Separator)
}
