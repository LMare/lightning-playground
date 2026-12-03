package bootstrap_test

import (
	"testing"

	config "github.com/Lmare/lightning-playground"
	"github.com/Lmare/lightning-playground/api/internal/bootstrap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Mail is a simnet toy: the api must refuse to start when a mail server is configured on any
// other network (design case 28). InitFactories needs no database, so it is the lowest layer
// that sees both settings.
func TestInitFactories_SMTPGuard(t *testing.T) {
	t.Run("mail server on a network other than simnet is refused", func(t *testing.T) {
		for _, network := range []string{"mainnet", "testnet", "regtest", ""} {
			factories, err := bootstrap.InitFactories(&config.Config{
				SMTPAddr:   "mailpit:1025",
				SMTPFrom:   "noreply@example.test",
				LndNetwork: network,
			})
			require.Error(t, err, "network %q", network)
			assert.Nil(t, factories, "network %q", network)
		}
	})

	t.Run("mail server on simnet gives a mailer", func(t *testing.T) {
		factories, err := bootstrap.InitFactories(&config.Config{
			SMTPAddr:   "mailpit:1025",
			SMTPFrom:   "noreply@example.test",
			LndNetwork: "simnet",
		})
		require.NoError(t, err)
		assert.NotNil(t, factories.Mailer)
	})

	t.Run("no mail server starts without mail on any network", func(t *testing.T) {
		for _, network := range []string{"simnet", "mainnet"} {
			factories, err := bootstrap.InitFactories(&config.Config{LndNetwork: network})
			require.NoError(t, err, "network %q", network)
			assert.Nil(t, factories.Mailer, "network %q", network)
		}
	})
}
