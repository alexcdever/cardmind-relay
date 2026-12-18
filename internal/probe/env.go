package probe

import "os"

var proxyEnvKeys = []string{
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
	"http_proxy", "https_proxy", "all_proxy", "no_proxy",
}

// ClearProxyEnv removes proxy environment variables so probes never detour
// through an ambient proxy.
func ClearProxyEnv() {
	for _, key := range proxyEnvKeys {
		_ = os.Unsetenv(key)
	}
}
