package domain_test

import (
	"strings"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin phase 2: peer labels.

func TestParsePeerPubKey(t *testing.T) {
	key := "02" + strings.Repeat("ab", 32) // 66 characters

	for _, raw := range []string{key, strings.ToUpper(key), "03" + strings.Repeat("aB", 32)} {
		got, err := domain.ParsePeerPubKey(raw)

		require.NoError(t, err, raw)
		assert.Equal(t, strings.ToLower(raw), string(got), "lower-cased")
	}

	for name, raw := range map[string]string{
		"empty":            "",
		"32 bytes":         key[:64],
		"65 characters":    key[:65],
		"67 characters":    key + "a",
		"34 bytes":         key + "ab",
		"not hexadecimal":  key[:65] + "g",
		"inner space":      key[:32] + " " + key[33:],
		"peer URI":         key + "@host:9735",
		"66 bytes, no hex": strings.Repeat("é", 33),
	} {
		_, err := domain.ParsePeerPubKey(raw)

		assert.ErrorIs(t, err, domain.ErrInvalidPeerPubKey, name)
	}
}

func TestParsePeerLabel_Valid(t *testing.T) {
	for name, c := range map[string]struct{ raw, want string }{
		"one character":              {"a", "a"},
		"64 characters":              {strings.Repeat("a", 64), strings.Repeat("a", 64)},
		"64 multibyte characters":    {strings.Repeat("é", 64), strings.Repeat("é", 64)},
		"trimmed":                    {"  Alice's node  ", "Alice's node"},
		"64 characters once trimmed": {" " + strings.Repeat("a", 64) + " ", strings.Repeat("a", 64)},
		"markup is just text":        {"<b>&\"'", "<b>&\"'"},
		"emoji":                      {"⚡ hub", "⚡ hub"},
	} {
		got, err := domain.ParsePeerLabel(c.raw)

		require.NoError(t, err, name)
		assert.Equal(t, c.want, got, name)
	}
}

func TestParsePeerLabel_Invalid(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":                   "",
		"blank":                   " \t ",
		"65 characters":           strings.Repeat("a", 65),
		"65 multibyte characters": strings.Repeat("é", 65),
		"newline":                 "Ali\nce",
		"tab":                     "Ali\tce",
		"NUL":                     "Ali\x00ce",
		"escape":                  "Ali\x1bce",
		"delete":                  "Ali\x7fce",
		"C1 control":              "Ali\u0085ce",
		"not UTF-8":               "Ali\xffce",
	} {
		_, err := domain.ParsePeerLabel(raw)

		assert.ErrorIs(t, err, domain.ErrInvalidPeerLabel, "%s: %q", name, raw)
	}
}
