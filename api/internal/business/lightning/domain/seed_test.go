package domain

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// words24 returns a fixed, deterministic 24-word list.
func words24() []string {
	words := make([]string, 24)
	for i := range words {
		words[i] = fmt.Sprintf("word%02d", i)
	}
	return words
}

// wallet-unlock-ux case 10: NewRecoverySeed only accepts exactly 24 non-empty words.
func TestNewRecoverySeed_RequiresExactly24NonEmptyWords(t *testing.T) {
	withEmptyWord := append([]string{}, words24()[:23]...)
	withEmptyWord = append(withEmptyWord, "")

	cases := map[string][]string{
		"nil":            nil,
		"empty":          {},
		"23 words":       words24()[:23],
		"25 words":       append(append([]string{}, words24()...), "extra"),
		"one empty word": withEmptyWord,
	}
	for name, words := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := NewRecoverySeed(words)
			assert.ErrorIs(t, err, ErrInvalidRecoverySeed)
		})
	}

	seed, err := NewRecoverySeed(words24())
	require.NoError(t, err)
	assert.Equal(t, words24(), seed.Words())
}

// wallet-unlock-ux case 10: Words() never lets a caller mutate the seed.
func TestRecoverySeed_WordsReturnsACopy(t *testing.T) {
	seed, err := NewRecoverySeed(words24())
	require.NoError(t, err)

	got := seed.Words()
	got[0] = "tampered"

	assert.Equal(t, "word00", seed.Words()[0], "mutating the returned slice must not affect the seed")
}

// wallet-unlock-ux case 10: fmt never prints the words, so a stray %v in a log stays safe.
func TestRecoverySeed_NeverPrintsTheWords(t *testing.T) {
	seed, err := NewRecoverySeed(words24())
	require.NoError(t, err)

	for _, format := range []string{"%v", "%s", "%#v", "%+v"} {
		out := fmt.Sprintf(format, seed)
		assert.Equal(t, "[redacted]", out, format)
		for _, w := range words24() {
			assert.NotContains(t, out, w, format)
		}
	}
}
