package probe

import (
	"os"
	"testing"
)

func TestClearProxyEnv(t *testing.T) {
	keys := []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"}
	for _, key := range keys {
		t.Setenv(key, "http://127.0.0.1:1")
	}
	t.Setenv("PROBE_KEEP_ENV", "keep")
	ClearProxyEnv()
	for _, key := range keys {
		if _, ok := os.LookupEnv(key); ok {
			t.Fatalf("%s still set after ClearProxyEnv", key)
		}
	}
	if os.Getenv("PROBE_KEEP_ENV") != "keep" {
		t.Fatal("ClearProxyEnv removed unrelated environment")
	}
}
