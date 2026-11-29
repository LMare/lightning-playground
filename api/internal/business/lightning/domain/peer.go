package domain

import (
	"errors"
	"strings"
)

var (
	// ErrPeerUnreachable is returned when the peer's address cannot be dialed (network failure).
	ErrPeerUnreachable = errors.New("peer unreachable")
	// ErrPeerAlreadyConnected is returned when the node is already connected to the peer.
	ErrPeerAlreadyConnected = errors.New("peer already connected")
	// ErrPeerNotOnline is returned when the peer is reachable but not connected, a precondition for
	// opening a channel with it.
	ErrPeerNotOnline = errors.New("peer not online")
)

// PeerAddress is the address of a Lightning peer: "<pubkey>@<host:port>".
type PeerAddress struct {
	PubKey string
	Host   string
}

// ParsePeerAddress parses a "<pubkey>@<host:port>" URI.
func ParsePeerAddress(uri string) (PeerAddress, error) {
	pubKey, host, found := strings.Cut(uri, "@")
	if !found || pubKey == "" || host == "" {
		return PeerAddress{}, ErrInvalidPeerAddress
	}
	return PeerAddress{PubKey: pubKey, Host: host}, nil
}
