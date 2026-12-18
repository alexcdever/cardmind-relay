package probe_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestListenDialRejectInvalidArgumentsWithExitTwo(t *testing.T) {
	bin := probeBinary(t)
	dir := newPrivateDir(t)
	keyA, peerA, _ := keygenIdentity(t, bin, dir, "a")
	_, peerB, _ := keygenIdentity(t, bin, dir, "b")
	_, relayID, _ := keygenIdentity(t, bin, dir, "r")
	closed := freeLoopbackPort(t)
	validRelay := fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", closed, relayID)
	badPEM := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(badPEM, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}

	base := func(role string) []string {
		args := []string{role, "-key", keyA, "-relay", validRelay, "-peer", peerB, "-timeout", "2s"}
		if role == "dial" {
			args = append(args, "-bytes", "1024")
		}
		return args
	}
	replace := func(args []string, flagName, value string) []string {
		out := append([]string(nil), args...)
		for i := 0; i+1 < len(out); i++ {
			if out[i] == flagName {
				out[i+1] = value
				return out
			}
		}
		return append(out, flagName, value)
	}
	removeFlag := func(args []string, flagName string) []string {
		out := []string{}
		for i := 0; i < len(args); i++ {
			if args[i] == flagName {
				i++
				continue
			}
			out = append(out, args[i])
		}
		return out
	}

	for _, role := range []string{"listen", "dial"} {
		args := base(role)
		cases := []struct {
			name string
			args []string
		}{
			{"missing key", removeFlag(args, "-key")},
			{"missing relay", removeFlag(args, "-relay")},
			{"missing peer", removeFlag(args, "-peer")},
			{"missing timeout", removeFlag(args, "-timeout")},
			{"empty key", replace(args, "-key", "")},
			{"relative key", replace(args, "-key", "relative.key")},
			{"extra positional", append(append([]string(nil), args...), "extra")},
			{"unknown insecure flag", append(append([]string(nil), args...), "-insecure")},
			{"unknown skip verify flag", append(append([]string(nil), args...), "-skip-verify")},
			{"timeout zero", replace(args, "-timeout", "0s")},
			{"timeout negative", replace(args, "-timeout", "-1s")},
			{"timeout below minimum", replace(args, "-timeout", "999ms")},
			{"timeout above maximum", replace(args, "-timeout", "301s")},
			{"timeout malformed", replace(args, "-timeout", "bogus")},
			{"invalid peer", replace(args, "-peer", "not-a-peer")},
			{"peer equals self", replace(args, "-peer", peerA)},
			{"peer equals relay", replace(args, "-peer", relayID)},
			{"missing ca file", append(append([]string(nil), args...), "-ca", filepath.Join(dir, "missing-ca.pem"))},
			{"invalid ca pem", append(append([]string(nil), args...), "-ca", badPEM)},
			{"plain ws", replace(args, "-relay", fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws/p2p/%s", closed, relayID))},
			{"dns without tls", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/443/ws/p2p/%s", relayID))},
			{"missing relay peer", replace(args, "-relay", "/dns/relay.example.com/tcp/443/tls/ws")},
			{"extra relay peer", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/443/tls/ws/p2p/%s/p2p/%s", relayID, peerB))},
			{"invalid relay peer", replace(args, "-relay", "/dns/relay.example.com/tcp/443/tls/ws/p2p/not-a-peer")},
			{"relay peer equals local", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/443/tls/ws/p2p/%s", peerA))},
			{"relay peer equals expected", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/443/tls/ws/p2p/%s", peerB))},
			{"public non 443", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/8443/tls/ws/p2p/%s", relayID))},
			{"public port zero", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/0/tls/ws/p2p/%s", relayID))},
			{"public bad port", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/99999/tls/ws/p2p/%s", relayID))},
			{"loopback port zero", replace(args, "-relay", fmt.Sprintf("/ip4/127.0.0.1/tcp/0/tls/sni/relay.example.com/ws/p2p/%s", relayID))},
			{"loopback missing sni", replace(args, "-relay", fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/ws/p2p/%s", closed, relayID))},
			{"non loopback ip", replace(args, "-relay", fmt.Sprintf("/ip4/192.0.2.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", closed, relayID))},
			{"http path component", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/443/tls/ws/http-path/relay/p2p/%s", relayID))},
			{"reserved tld dns", replace(args, "-relay", fmt.Sprintf("/dns/relay.onion/tcp/443/tls/ws/p2p/%s", relayID))},
			{"localhost dns", replace(args, "-relay", fmt.Sprintf("/dns/localhost/tcp/443/tls/ws/p2p/%s", relayID))},
			{"ip literal dns", replace(args, "-relay", fmt.Sprintf("/dns/127.0.0.1/tcp/443/tls/ws/p2p/%s", relayID))},
			{"numeric tld dns", replace(args, "-relay", fmt.Sprintf("/dns/relay.123/tcp/443/tls/ws/p2p/%s", relayID))},
			{"reserved sni", replace(args, "-relay", fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.local/ws/p2p/%s", closed, relayID))},
			{"wss alias", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/443/wss/p2p/%s", relayID))},
			{"missing ws", replace(args, "-relay", fmt.Sprintf("/dns/relay.example.com/tcp/443/tls/p2p/%s", relayID))},
		}
		if role == "dial" {
			cases = append(cases,
				struct {
					name string
					args []string
				}{"bytes zero", replace(args, "-bytes", "0")},
				struct {
					name string
					args []string
				}{"bytes negative", replace(args, "-bytes", "-1")},
				struct {
					name string
					args []string
				}{"bytes below min", replace(args, "-bytes", "63")},
				struct {
					name string
					args []string
				}{"bytes above max", replace(args, "-bytes", "131073")},
				struct {
					name string
					args []string
				}{"bytes malformed", replace(args, "-bytes", "abc")},
			)
		} else {
			cases = append(cases, struct {
				name string
				args []string
			}{"listen rejects bytes", append(append([]string(nil), args...), "-bytes", "1024")})
		}
		for _, tc := range cases {
			t.Run(role+"/"+tc.name, func(t *testing.T) {
				res := runCLI(t, bin, tc.args...)
				if res.code != 2 {
					t.Fatalf("exit = %d, want 2; stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
				}
				if res.stdout != "" {
					t.Fatalf("argument error wrote stdout=%q", res.stdout)
				}
				if res.stderr == "" {
					t.Fatal("argument error wrote no stderr")
				}
			})
		}
	}
}

func TestListenDialAcceptValidFormsAndRejectUntrustedTLS(t *testing.T) {
	bin := probeBinary(t)
	dir := newPrivateDir(t)
	keyA, peerA, keyDataA := keygenIdentity(t, bin, dir, "a")
	keyB, peerB, keyDataB := keygenIdentity(t, bin, dir, "b")
	_, relayID, _ := keygenIdentity(t, bin, dir, "r")
	ca1 := newTestCA(t, dir, "ca1")
	ca2 := newTestCA(t, dir, "ca2")
	goodCert := ca1.issue(t, "relay.example.com")
	otherCert := ca1.issue(t, "other.example.com")
	server := startTLSProbeServer(t, goodCert)
	otherServer := startTLSProbeServer(t, otherCert)

	closed := freeLoopbackPort(t)
	closedRelay := fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", closed, relayID)
	serverRelay := func(sni string, port int) string {
		return fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/%s/ws/p2p/%s", port, sni, relayID)
	}
	publicRelay := fmt.Sprintf("/dns/relay.example.com/tcp/443/tls/ws/p2p/%s", relayID)

	t.Run("valid loopback form reaches runtime failure", func(t *testing.T) {
		res := runCLI(t, bin, "listen", "-key", keyA, "-relay", closedRelay, "-peer", peerB, "-timeout", "2s")
		if res.code != 1 {
			t.Fatalf("listen exit = %d, want 1; stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
		}
		requireNoSuccessJSON(t, res.stdout)
		res = runCLI(t, bin, "dial", "-key", keyB, "-relay", closedRelay, "-peer", peerA, "-timeout", "2s", "-bytes", "64")
		if res.code != 1 {
			t.Fatalf("dial exit = %d, want 1; stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
		}
		res = runCLI(t, bin, "dial", "-key", keyB, "-relay", closedRelay, "-peer", peerA, "-timeout", "2s")
		if res.code != 1 {
			t.Fatalf("dial default bytes exit = %d, want 1; stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
		}
		res = runCLI(t, bin, "dial", "-key", keyB, "-relay", closedRelay, "-peer", peerA, "-timeout", "2s", "-bytes", "131072")
		if res.code != 1 {
			t.Fatalf("dial max bytes exit = %d, want 1; stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
		}
	})
	t.Run("valid public dns form is accepted by argument parsing without network", func(t *testing.T) {
		start := time.Now()
		missingKey := filepath.Join(dir, "missing-public.key")
		res := runCLI(t, bin, "listen", "-key", missingKey, "-relay", publicRelay, "-peer", peerB, "-timeout", "1s")
		if res.code != 1 {
			t.Fatalf("public form exit = %d, want runtime failure 1; stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("public form took too long: %s", time.Since(start))
		}
		if res.stdout != "" {
			t.Fatalf("public form wrote stdout=%q", res.stdout)
		}
		if !strings.Contains(res.stderr, "identity file unavailable") {
			t.Fatalf("public form did not fail at identity loading: stderr=%q", res.stderr)
		}
		if strings.Contains(res.stderr, "connect relay") || strings.Contains(res.stderr, "failed to dial") {
			t.Fatalf("public form reached network connect: stderr=%q", res.stderr)
		}
	})

	scenarios := []struct {
		name   string
		role   string
		key    string
		peer   string
		relay  string
		caFile string
		keyRaw []byte
		args   []string
	}{
		{"listen no ca untrusted", "listen", keyA, peerB, serverRelay("relay.example.com", server.port), "", keyDataA, nil},
		{"dial no ca untrusted", "dial", keyB, peerA, serverRelay("relay.example.com", server.port), "", keyDataB, []string{"-bytes", "128"}},
		{"listen wrong ca", "listen", keyA, peerB, serverRelay("relay.example.com", server.port), ca2.path, keyDataA, nil},
		{"dial wrong ca", "dial", keyB, peerA, serverRelay("relay.example.com", server.port), ca2.path, keyDataB, []string{"-bytes", "128"}},
		{"listen wrong sni", "listen", keyA, peerB, serverRelay("wrong.example.com", server.port), ca1.path, keyDataA, nil},
		{"dial wrong sni", "dial", keyB, peerA, serverRelay("wrong.example.com", server.port), ca1.path, keyDataB, []string{"-bytes", "128"}},
		{"listen wrong cert domain", "listen", keyA, peerB, serverRelay("relay.example.com", otherServer.port), ca1.path, keyDataA, nil},
		{"dial wrong cert domain", "dial", keyB, peerA, serverRelay("relay.example.com", otherServer.port), ca1.path, keyDataB, []string{"-bytes", "128"}},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			args := []string{sc.role, "-key", sc.key, "-relay", sc.relay, "-peer", sc.peer, "-timeout", "2s"}
			if sc.caFile != "" {
				args = append(args, "-ca", sc.caFile)
			}
			args = append(args, sc.args...)
			res := runCLI(t, bin, args...)
			if res.code != 1 {
				t.Fatalf("exit = %d, want 1; stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
			}
			if res.stderr == "" {
				t.Fatal("runtime failure wrote no stderr")
			}
			requireNoSuccessJSON(t, res.stdout)
			assertNoKeyLeak(t, sc.keyRaw, res.stdout, res.stderr)
		})
	}
	t.Run("untrusted error does not leak key or voucher", func(t *testing.T) {
		res := runCLI(t, bin, "listen", "-key", keyA, "-relay", serverRelay("relay.example.com", server.port), "-peer", peerB, "-timeout", "2s")
		if res.code == 0 {
			t.Fatal("listen accepted untrusted certificate")
		}
		assertNoKeyLeak(t, keyDataA, res.stdout, res.stderr)
		if strings.Contains(strings.ToLower(res.stdout+res.stderr), "voucher") {
			t.Fatalf("failure output mentions voucher internals: %q", res.stdout+res.stderr)
		}
	})
}
