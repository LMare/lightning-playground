package common

import (
	"log"
	"net/http"
)

// ReadinessCheck returns an error when a dependency needed to serve requests is unusable.
type ReadinessCheck func() error

type ProbeHandler struct {
	readinessChecks []ReadinessCheck
}

func NewProbeHandler(readinessChecks ...ReadinessCheck) *ProbeHandler {
	return &ProbeHandler{readinessChecks: readinessChecks}
}

// HandleHealth checks if the application is healthy and can respond to requests
func (h *ProbeHandler) HandleHealth(w http.ResponseWriter, r *http.Request) {
	JSONResponse(w, "OK")
}

// HandleReady checks if the application is ready to serve requests: 503 if a check fails.
func (h *ProbeHandler) HandleReady(w http.ResponseWriter, r *http.Request) {
	for _, check := range h.readinessChecks {
		if err := check(); err != nil {
			log.Printf("[WARN] not ready: %v", err)
			http.Error(w, "Not ready", http.StatusServiceUnavailable)
			return
		}
	}
	JSONResponse(w, "OK")
}
