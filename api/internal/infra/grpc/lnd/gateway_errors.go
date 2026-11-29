package lnd

import (
	"strings"

	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
	"google.golang.org/grpc/status"
)

// lndErrorRule maps a fragment of the LND error text to a domain sentinel.
type lndErrorRule struct {
	fragment string
	sentinel error
}

// toDomainError matches the LND error text against rules, in order, and wraps err with the first
// sentinel that matches: the raw LND text stays in the log message (via the AppError chain), never
// in the sentinel itself. An unmatched error keeps today's behaviour (wrapped with err, no sentinel).
func toDomainError(message string, err error, rules []lndErrorRule) error {
	msg := status.Convert(err).Message()
	for _, rule := range rules {
		if strings.Contains(msg, rule.fragment) {
			return exception.NewError(message+": "+msg, rule.sentinel)
		}
	}
	return exception.NewError(message, err)
}
