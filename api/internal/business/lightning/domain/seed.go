package domain

import "errors"

// ErrInvalidRecoverySeed is returned when a recovery seed is not exactly 24 non-empty words.
var ErrInvalidRecoverySeed = errors.New("invalid recovery seed")

// recoverySeedWordCount is the number of words of an aezeed mnemonic.
const recoverySeedWordCount = 24

// RecoverySeed is the 24-word mnemonic of a newly created wallet. It is shown once, to the human
// only, and never printed by fmt: String and GoString always return "[redacted]".
type RecoverySeed struct{ words []string }

// NewRecoverySeed requires exactly 24 non-empty words.
func NewRecoverySeed(words []string) (RecoverySeed, error) {
	if len(words) != recoverySeedWordCount {
		return RecoverySeed{}, ErrInvalidRecoverySeed
	}
	for _, w := range words {
		if w == "" {
			return RecoverySeed{}, ErrInvalidRecoverySeed
		}
	}
	copied := make([]string, len(words))
	copy(copied, words)
	return RecoverySeed{words: copied}, nil
}

// Words returns a copy of the 24 words, so the caller cannot mutate the seed.
func (s RecoverySeed) Words() []string {
	copied := make([]string, len(s.words))
	copy(copied, s.words)
	return copied
}

// String never prints the words: a stray %v/%s in a log must stay safe.
func (s RecoverySeed) String() string { return "[redacted]" }

// GoString never prints the words either (%#v).
func (s RecoverySeed) GoString() string { return "[redacted]" }
