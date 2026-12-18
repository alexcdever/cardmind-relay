package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

const (
	maxConfigBytes = 64 << 10
	announceDomain = "relay.p04.example"
)

var (
	rootFields  = map[string]bool{"listen": true, "announce": true, "key_file": true, "management_listen": true, "allowed_peers": true, "limits": true}
	limitFields = map[string]bool{
		"reservation_ttl_seconds": true, "max_reservations": true, "max_reservations_per_peer": true,
		"max_reservations_per_ip": true, "max_circuits_per_peer": true, "circuit_duration_seconds": true,
		"circuit_bytes": true, "buffer_size": true, "max_streams": true, "max_connections": true,
		"max_memory_bytes": true,
	}
	dnsLabelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Config is the validated relay configuration.
type Config struct {
	Listen         ma.Multiaddr
	Announce       ma.Multiaddr
	KeyFile        string
	ManagementAddr string
	AllowedPeers   []peer.ID
	Limits         Limits
}

// Limits are the explicit relay and libp2p resource bounds.
type Limits struct {
	ReservationTTL         time.Duration
	MaxReservations        int
	MaxReservationsPerPeer int
	MaxReservationsPerIP   int
	MaxCircuitsPerPeer     int
	CircuitDuration        time.Duration
	CircuitBytes           int64
	BufferSize             int
	MaxStreams             int
	MaxConnections         int
	MaxMemoryBytes         int64
}

// DefaultLimits returns the low-memory default resource bounds.
func DefaultLimits() Limits {
	return Limits{
		ReservationTTL:         10 * time.Minute,
		MaxReservations:        16,
		MaxReservationsPerPeer: 1,
		MaxReservationsPerIP:   8,
		MaxCircuitsPerPeer:     2,
		CircuitDuration:        300 * time.Second,
		CircuitBytes:           1 << 20,
		BufferSize:             2048,
		MaxStreams:             64,
		MaxConnections:         32,
		MaxMemoryBytes:         32 << 20,
	}
}

// Load reads and strictly validates a relay configuration file.
func Load(path string) (Config, error) {
	if !cleanAbsPath(path) {
		return Config{}, errors.New("config path must be absolute and clean")
	}
	data, err := readConfigFile(path)
	if err != nil {
		return Config{}, err
	}
	root, err := parseStrictJSON(data)
	if err != nil {
		return Config{}, err
	}
	return decodeConfig(root)
}

func cleanAbsPath(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && path != string(filepath.Separator)
}

func readConfigFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("config file unavailable")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return nil, errors.New("config file unreadable")
	}
	if len(data) == 0 || len(data) > maxConfigBytes {
		return nil, errors.New("config file size invalid")
	}
	return data, nil
}

func parseStrictJSON(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := parseJSONValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing config data")
	}
	root, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("config root must be an object")
	}
	return root, nil
}

func parseJSONValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, errors.New("invalid config JSON")
	}
	switch t := token.(type) {
	case json.Delim:
		if t == '{' {
			return parseJSONObject(dec)
		}
		if t == '[' {
			return parseJSONArray(dec)
		}
		return nil, errors.New("invalid config JSON")
	case string, json.Number, bool, nil:
		return t, nil
	default:
		return nil, errors.New("invalid config JSON")
	}
}

func parseJSONObject(dec *json.Decoder) (map[string]any, error) {
	out := make(map[string]any)
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return nil, errors.New("invalid config JSON")
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("invalid config JSON")
		}
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf("duplicate config field %q", key)
		}
		value, err := parseJSONValue(dec)
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
	end, err := dec.Token()
	if err != nil {
		return nil, errors.New("invalid config JSON")
	}
	if end != json.Delim('}') {
		return nil, errors.New("invalid config JSON")
	}
	return out, nil
}

func parseJSONArray(dec *json.Decoder) ([]any, error) {
	out := []any{}
	for dec.More() {
		value, err := parseJSONValue(dec)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	end, err := dec.Token()
	if err != nil {
		return nil, errors.New("invalid config JSON")
	}
	if end != json.Delim(']') {
		return nil, errors.New("invalid config JSON")
	}
	return out, nil
}

func decodeConfig(root map[string]any) (Config, error) {
	if err := rejectUnknown(root, rootFields); err != nil {
		return Config{}, err
	}
	listenRaw, announceRaw, keyFile, mgmtRaw, err := decodeRequiredStrings(root)
	if err != nil {
		return Config{}, err
	}
	listen, err := parseListen(listenRaw)
	if err != nil {
		return Config{}, err
	}
	announce, err := parseAnnounce(announceRaw)
	if err != nil {
		return Config{}, err
	}
	mgmt, err := parseManagement(mgmtRaw)
	if err != nil {
		return Config{}, err
	}
	peers, err := parsePeers(root)
	if err != nil {
		return Config{}, err
	}
	limits, err := parseRootLimits(root)
	if err != nil {
		return Config{}, err
	}
	return Config{Listen: listen, Announce: announce, KeyFile: keyFile, ManagementAddr: mgmt, AllowedPeers: peers, Limits: limits}, nil
}

func rejectUnknown(obj map[string]any, allowed map[string]bool) error {
	for key := range obj {
		if !allowed[key] {
			return fmt.Errorf("unknown config field %q", key)
		}
	}
	return nil
}

func requireString(root map[string]any, key string) (string, error) {
	raw, ok := root[key]
	if !ok {
		return "", fmt.Errorf("missing config field %q", key)
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("config field %q must be a string", key)
	}
	return value, nil
}

func decodeRequiredStrings(root map[string]any) (string, string, string, string, error) {
	keys := []string{"listen", "announce", "key_file", "management_listen"}
	values := make([]string, 4)
	for i, key := range keys {
		value, err := requireString(root, key)
		if err != nil {
			return "", "", "", "", err
		}
		values[i] = value
	}
	if !cleanAbsPath(values[2]) {
		return "", "", "", "", errors.New("key_file must be an absolute clean path")
	}
	return values[0], values[1], values[2], values[3], nil
}

func parseListen(raw string) (ma.Multiaddr, error) {
	addr, err := ma.NewMultiaddr(raw)
	if err != nil {
		return nil, errors.New("invalid listen address")
	}
	protos := addr.Protocols()
	if len(protos) != 3 {
		return nil, errors.New("listen must be a loopback ws address")
	}
	if err := requireLoopback(addr, protos[0].Code); err != nil {
		return nil, err
	}
	if err := requirePort(addr, protos[1].Code, 1, 65535); err != nil {
		return nil, err
	}
	if protos[2].Code != ma.P_WS {
		return nil, errors.New("listen must use ws")
	}
	return addr, nil
}

func requireLoopback(addr ma.Multiaddr, code int) error {
	switch code {
	case ma.P_IP4:
		return requireLoopback4(addr)
	case ma.P_IP6:
		return requireLoopback6(addr)
	default:
		return errors.New("listen host must be loopback IP")
	}
}

func requireLoopback4(addr ma.Multiaddr) error {
	value, err := addr.ValueForProtocol(ma.P_IP4)
	if err != nil {
		return errors.New("invalid listen IPv4")
	}
	ip := net.ParseIP(value)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("listen IPv4 must be loopback")
	}
	return nil
}

func requireLoopback6(addr ma.Multiaddr) error {
	value, err := addr.ValueForProtocol(ma.P_IP6)
	if err != nil {
		return errors.New("invalid listen IPv6")
	}
	ip := net.ParseIP(value)
	if ip == nil || !ip.Equal(net.IPv6loopback) {
		return errors.New("listen IPv6 must be loopback")
	}
	return nil
}

func requirePort(addr ma.Multiaddr, code, min, max int) error {
	if code != ma.P_TCP {
		return errors.New("address must use tcp")
	}
	portRaw, err := addr.ValueForProtocol(ma.P_TCP)
	if err != nil {
		return errors.New("invalid tcp port")
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil || port < min || port > max {
		return errors.New("tcp port out of range")
	}
	return nil
}

func parseAnnounce(raw string) (ma.Multiaddr, error) {
	addr, err := ma.NewMultiaddr(raw)
	if err != nil {
		return nil, errors.New("invalid announce address")
	}
	protos := addr.Protocols()
	if len(protos) != 4 {
		return nil, errors.New("announce must be public DNS tcp/443 tls ws")
	}
	hostCode := protos[0].Code
	if !isDNSProtocol(hostCode) {
		return nil, errors.New("announce host must be DNS")
	}
	if err := validatePublicDNS(addr, hostCode); err != nil {
		return nil, err
	}
	if err := requirePort(addr, protos[1].Code, 443, 443); err != nil {
		return nil, errors.New("announce must use tcp/443")
	}
	if protos[2].Code != ma.P_TLS || protos[3].Code != ma.P_WS {
		return nil, errors.New("announce must use tls/ws")
	}
	return addr, nil
}

func isDNSProtocol(code int) bool {
	switch code {
	case ma.P_DNS, ma.P_DNS4, ma.P_DNS6:
		return true
	default:
		return false
	}
}

func validatePublicDNS(addr ma.Multiaddr, code int) error {
	host, err := addr.ValueForProtocol(code)
	if err != nil {
		return errors.New("invalid announce DNS")
	}
	return validateDomainName(strings.ToLower(host))
}

func validateDomainName(host string) error {
	if len(host) > 253 || strings.HasSuffix(host, ".") {
		return errors.New("announce DNS shape invalid")
	}
	if net.ParseIP(host) != nil {
		return errors.New("announce DNS must not be an IP")
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 || invalidTLD(labels[len(labels)-1]) {
		return errors.New("announce DNS must be public")
	}
	return validateDNSLabels(labels)
}

func invalidTLD(tld string) bool {
	if isReservedTLD(tld) {
		return true
	}
	return isAllDigits(tld)
}

func validateDNSLabels(labels []string) error {
	for _, label := range labels {
		if !dnsLabelPattern.MatchString(label) {
			return errors.New("announce DNS label invalid")
		}
	}
	return nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func isReservedTLD(tld string) bool {
	switch tld {
	case "localhost", "local", "test", "invalid", "arpa", "internal", "onion", "alt":
		return true
	default:
		return false
	}
}

func parseManagement(raw string) (string, error) {
	host, portRaw, err := net.SplitHostPort(raw)
	if err != nil {
		return "", errors.New("management_listen must be host:port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", errors.New("management_listen must be loopback IP")
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil || port < 1 || port > 65535 {
		return "", errors.New("management port out of range")
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), nil
}

func parsePeers(root map[string]any) ([]peer.ID, error) {
	raw, ok := root["allowed_peers"]
	if !ok {
		return nil, errors.New("missing config field \"allowed_peers\"")
	}
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil, errors.New("allowed_peers must be a non-empty array")
	}
	return decodePeerList(items)
}

func decodePeerList(items []any) ([]peer.ID, error) {
	ids := make([]peer.ID, 0, len(items))
	seen := make(map[peer.ID]struct{}, len(items))
	for _, item := range items {
		id, err := decodePeer(item)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[id]; dup {
			return nil, errors.New("allowed_peers contains duplicate peer ID")
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

func decodePeer(item any) (peer.ID, error) {
	text, ok := item.(string)
	if !ok || text == "" {
		return "", errors.New("allowed_peers entries must be non-empty strings")
	}
	id, err := peer.Decode(text)
	if err != nil {
		return "", errors.New("allowed_peers contains invalid peer ID")
	}
	return id, nil
}

func parseRootLimits(root map[string]any) (Limits, error) {
	raw, ok := root["limits"]
	if !ok {
		return DefaultLimits(), nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return Limits{}, errors.New("limits must be an object")
	}
	return parseLimits(obj, DefaultLimits())
}

type limitRule struct {
	key string
	min int64
	max int64
}

var limitRules = []limitRule{
	{key: "reservation_ttl_seconds", min: 1, max: 604800},
	{key: "max_reservations", min: 1, max: 4096},
	{key: "max_reservations_per_peer", min: 1, max: 64},
	{key: "max_reservations_per_ip", min: 1, max: 4096},
	{key: "max_circuits_per_peer", min: 1, max: 256},
	{key: "circuit_duration_seconds", min: 1, max: 86400},
	{key: "circuit_bytes", min: 1, max: 1 << 30},
	{key: "buffer_size", min: 512, max: 65536},
	{key: "max_streams", min: 1, max: 65536},
	{key: "max_connections", min: 1, max: 65536},
	{key: "max_memory_bytes", min: 1 << 20, max: 8 << 30},
}

func parseLimits(obj map[string]any, base Limits) (Limits, error) {
	if err := rejectUnknown(obj, limitFields); err != nil {
		return Limits{}, err
	}
	values := defaultLimitValues(base)
	for _, rule := range limitRules {
		raw, exists := obj[rule.key]
		if !exists {
			continue
		}
		value, err := parseLimitValue(raw, rule)
		if err != nil {
			return Limits{}, err
		}
		values[rule.key] = value
	}
	base.ReservationTTL = time.Duration(values["reservation_ttl_seconds"]) * time.Second
	base.MaxReservations = int(values["max_reservations"])
	base.MaxReservationsPerPeer = int(values["max_reservations_per_peer"])
	base.MaxReservationsPerIP = int(values["max_reservations_per_ip"])
	base.MaxCircuitsPerPeer = int(values["max_circuits_per_peer"])
	base.CircuitDuration = time.Duration(values["circuit_duration_seconds"]) * time.Second
	base.CircuitBytes = values["circuit_bytes"]
	base.BufferSize = int(values["buffer_size"])
	base.MaxStreams = int(values["max_streams"])
	base.MaxConnections = int(values["max_connections"])
	base.MaxMemoryBytes = values["max_memory_bytes"]
	return base, nil
}

func defaultLimitValues(base Limits) map[string]int64 {
	return map[string]int64{
		"reservation_ttl_seconds":   int64(base.ReservationTTL / time.Second),
		"max_reservations":          int64(base.MaxReservations),
		"max_reservations_per_peer": int64(base.MaxReservationsPerPeer),
		"max_reservations_per_ip":   int64(base.MaxReservationsPerIP),
		"max_circuits_per_peer":     int64(base.MaxCircuitsPerPeer),
		"circuit_duration_seconds":  int64(base.CircuitDuration / time.Second),
		"circuit_bytes":             base.CircuitBytes,
		"buffer_size":               int64(base.BufferSize),
		"max_streams":               int64(base.MaxStreams),
		"max_connections":           int64(base.MaxConnections),
		"max_memory_bytes":          base.MaxMemoryBytes,
	}
}

const zeroLimitValue int64 = 0

func parseLimitValue(raw any, rule limitRule) (int64, error) {
	number, ok := raw.(json.Number)
	if !ok {
		return zeroLimitValue, fmt.Errorf("limit %q must be an integer", rule.key)
	}
	value, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil {
		return zeroLimitValue, fmt.Errorf("limit %q must be an integer", rule.key)
	}
	if value < rule.min || value > rule.max {
		return zeroLimitValue, fmt.Errorf("limit %q out of range", rule.key)
	}
	return value, nil
}
