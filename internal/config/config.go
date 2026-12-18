package config

import (
	"errors"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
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

var errNotImplemented = errors.New("not implemented")

// Load reads and strictly validates a relay configuration file.
func Load(path string) (Config, error) {
	return Config{}, errNotImplemented
}
