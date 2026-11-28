package common_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
	"github.com/stretchr/testify/assert"
)

func probe(handler http.HandlerFunc, path string) int {
	rr := httptest.NewRecorder()
	handler(rr, httptest.NewRequest(http.MethodGet, path, nil))
	return rr.Code
}

// /ready answers 503 while any dependency check fails and recovers with it; liveness does not
// depend on the checks, so that an unreachable broker never restarts the api.
func TestProbeHandler_ReadinessChecks(t *testing.T) {
	var brokerErr error
	h := common.NewProbeHandler(
		func() error { return nil },
		func() error { return brokerErr },
	)

	assert.Equal(t, http.StatusOK, probe(h.HandleReady, "/ready"), "every check passes")

	brokerErr = errors.New("not connected")
	assert.Equal(t, http.StatusServiceUnavailable, probe(h.HandleReady, "/ready"), "one check fails")
	assert.Equal(t, http.StatusOK, probe(h.HandleHealth, "/health"), "liveness ignores the checks")

	brokerErr = nil
	assert.Equal(t, http.StatusOK, probe(h.HandleReady, "/ready"), "the check passes again")
}
