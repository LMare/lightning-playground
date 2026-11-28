package domain_test

import (
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/stretchr/testify/assert"
)

// A recipient always belongs to a session; the tab is optional (the whole session is then targeted).
func TestNewRecipient(t *testing.T) {
	tab, err := domain.NewRecipient("session", "tab")
	assert.NoError(t, err)
	assert.Equal(t, "session", tab.SessionID)
	assert.Equal(t, "tab", tab.TabID)

	session, err := domain.NewRecipient("session", "")
	assert.NoError(t, err)
	assert.Equal(t, "session", session.SessionID)
	assert.Empty(t, session.TabID)

	for _, tabID := range []string{"", "tab"} {
		_, err = domain.NewRecipient("", tabID)
		assert.Error(t, err, "a session is required (tab %q)", tabID)
	}
}
