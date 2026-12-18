package identity

import (
	"errors"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

var errNotImplemented = errors.New("not implemented")

type Identity struct {
	Key crypto.PrivKey
	ID  peer.ID
}

func Init(keyPath string) (peer.ID, error) {
	return "", errNotImplemented
}

func Load(keyPath string) (Identity, error) {
	return Identity{}, errNotImplemented
}
