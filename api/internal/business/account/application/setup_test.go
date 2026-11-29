package application_test

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/application"
	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingSetups struct {
	port.SetupRepository
	codes []domain.SetupCode
}

func (r *recordingSetups) AddCode(_ context.Context, code domain.SetupCode) error {
	r.codes = append(r.codes, code)
	return nil
}

// users-admin case 32
func TestIssueCode_StoresOnlyTheHash(t *testing.T) {
	setups := &recordingSetups{}
	service := application.NewSetupService(noAccounts{}, setups, unusedSessions{}, &spyHasher{}, fixedClock{now})

	first, err := service.IssueCode(context.Background())
	require.NoError(t, err)
	second, err := service.IssueCode(context.Background())
	require.NoError(t, err)

	assert.NotEqual(t, first, second)
	require.Len(t, setups.codes, 2)
	assert.NotEqual(t, setups.codes[0].Hash, setups.codes[1].Hash)
	for i, plain := range []string{first, second} {
		compact := strings.ReplaceAll(plain, "-", "")
		assert.GreaterOrEqual(t, len(compact), 16, "at least 80 bits in base32")

		stored := setups.codes[i]
		ofPlain, ofCompact := sha256.Sum256([]byte(plain)), sha256.Sum256([]byte(compact))
		assert.Contains(t, [][]byte{ofPlain[:], ofCompact[:]}, stored.Hash, "the SHA-256 of the code")
		assert.True(t, stored.IsValid(now), "valid when issued")
		assert.True(t, stored.IsValid(now.Add(24*time.Hour-time.Second)), "valid for 24 hours")
		assert.False(t, stored.IsValid(now.Add(24*time.Hour+time.Second)), "expired after 24 hours")
	}
}
