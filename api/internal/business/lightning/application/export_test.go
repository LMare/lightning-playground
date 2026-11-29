package application

import "time"

// SetFollowTimings overrides the follow timings of s, so unit tests do not have to wait for the
// production defaults (2 min follow timeout, 1 s probe interval). Test-only (white-box) helper.
func SetFollowTimings(s *NodeService, followTimeout, probeInterval time.Duration) {
	s.followTimeout = followTimeout
	s.probeInterval = probeInterval
}
