package authhttp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

const (
	// defaultSessionCheckInterval is used when no positive interval is configured.
	defaultSessionCheckInterval = 10 * time.Second
	// sessionCheckTimeout bounds one check, so that a stuck session store ends the response too.
	sessionCheckTimeout = 5 * time.Second
)

// EndWithSession protects a long-lived response, which RequireAuth only checks when it starts: the
// session is read again every sessionCheckInterval, and the request context is cancelled once it is
// revoked or expired (or cannot be checked). The store is polled because another api instance may
// be the one revoking it. next must return when its request context ends.
func (h *Handler) EndWithSession(next func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go h.watchSession(ctx, cancel, tokenOf(r))
		next(w, r.WithContext(ctx))
	}
}

// watchSession calls end as soon as the session of the token is no longer valid. It returns when
// ctx ends.
func (h *Handler) watchSession(ctx context.Context, end context.CancelFunc, token string) {
	ticker := time.NewTicker(h.sessionCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		checkCtx, cancel := context.WithTimeout(ctx, sessionCheckTimeout)
		err := h.auth.CheckSession(checkCtx, token)
		cancel()
		if err == nil {
			continue
		}
		if !errors.Is(err, domain.ErrSessionInvalid) && ctx.Err() == nil {
			common.LogException(err)
		}
		end()
		return
	}
}
