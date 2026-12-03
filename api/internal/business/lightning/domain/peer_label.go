package domain

import (
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrInvalidPeerPubKey is returned when a peer public key is not 66 hexadecimal characters.
	ErrInvalidPeerPubKey = errors.New("invalid peer public key")
	// ErrInvalidPeerLabel is returned when a peer label is empty, too long or holds control characters.
	ErrInvalidPeerLabel = errors.New("invalid peer label")
)

const (
	peerPubKeyLength = 66
	peerLabelMax     = 64
)

// PeerPubKey is the compressed public key of a peer: 66 lower-case hexadecimal characters.
type PeerPubKey string

// ParsePeerPubKey validates a peer public key and lower-cases it.
func ParsePeerPubKey(raw string) (PeerPubKey, error) {
	if len(raw) != peerPubKeyLength {
		return "", ErrInvalidPeerPubKey
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return "", ErrInvalidPeerPubKey
	}
	return PeerPubKey(strings.ToLower(raw)), nil
}

// ParsePeerLabel trims a label and checks it: 1 to 64 characters, valid UTF-8, no control character.
func ParsePeerLabel(raw string) (string, error) {
	label := strings.TrimSpace(raw)
	if label == "" || !utf8.ValidString(label) || utf8.RuneCountInString(label) > peerLabelMax {
		return "", ErrInvalidPeerLabel
	}
	for _, r := range label {
		if unicode.IsControl(r) {
			return "", ErrInvalidPeerLabel
		}
	}
	return label, nil
}

// PeerLabel is the name an admin gave to a peer.
type PeerLabel struct {
	PubKey PeerPubKey
	Label  string
}
