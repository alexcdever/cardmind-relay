package probe

import (
	"encoding/json"
	"io"
)

// ReadyEvent is emitted on stdout once a listener reservation is validated.
type ReadyEvent struct {
	Event                string   `json:"event"`
	Role                 string   `json:"role"`
	Peer                 string   `json:"peer"`
	Relay                string   `json:"relay"`
	AnnounceAddrs        []string `json:"announce_addrs"`
	VoucherVerified      bool     `json:"voucher_verified"`
	LimitBytes           uint64   `json:"limit_bytes"`
	LimitDurationSeconds uint64   `json:"limit_duration_seconds"`
}

// WriteJSONLine writes a single machine-readable JSON line.
func WriteJSONLine(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(value)
}

// ResultEvent is the machine-readable final output of one probe endpoint.
type ResultEvent struct {
	Event              string   `json:"event"`
	Role               string   `json:"role"`
	Peer               string   `json:"peer"`
	RemotePeer         string   `json:"remote_peer"`
	Relay              string   `json:"relay"`
	Path               string   `json:"path"`
	Limited            bool     `json:"limited"`
	Transport          string   `json:"transport"`
	Security           string   `json:"security"`
	ConnStateTransport string   `json:"connstate_transport"`
	ConnStateSecurity  string   `json:"connstate_security"`
	ListenAddrs        []string `json:"listen_addrs"`
	SentBytes          int      `json:"sent_bytes"`
	ReceivedBytes      int      `json:"received_bytes"`
	EchoedBytes        int      `json:"echoed_bytes"`
	Verified           bool     `json:"verified"`
}
