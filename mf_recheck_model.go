//go:build mygo_mf_stage_diag && mygo_mf_stage_recheck

package main

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	recheckTarget      = home + "watch/so41178183"
	recheckLimit       = 4 * time.Minute
	recheckPlaybackEnd = 210 * time.Second
)

type recheckPhase uint32

const (
	recheckInitial recheckPhase = iota
	recheckManual
	recheckStarting
	recheckPlaying
)

func (p recheckPhase) name() string {
	switch p {
	case recheckInitial:
		return "startup-login"
	case recheckManual:
		return "manual-recheck"
	case recheckStarting:
		return "starting-mf"
	default:
		return "playing-mf"
	}
}

func recheckOptIn(value string, args []string, reportOverride string) (bool, bool) {
	if value == "" {
		return false, true
	}
	valid := value == "1" && len(args) == 0 && reportOverride == ""
	return valid, valid
}

// Only the completion of the expected request may advance the scenario.
func recheckTransition(phase recheckPhase, expected, ticket uint64, state loginState, applied, expired bool) (next recheckPhase, failure string) {
	if phase >= recheckStarting || expected == 0 || ticket != expected {
		return phase, ""
	}
	switch {
	case expired:
		return phase, "login-timeout"
	case !applied && state != loginUnknown:
		return phase, "login-result-superseded"
	case state == loginGuest:
		return phase, "login-required"
	case state != loginAuthenticated || !applied:
		return phase, "login-unavailable"
	default:
		return phase + 1, ""
	}
}

func recheckPicture(size [2]int, ready, confirmed, ended bool, position time.Duration) (playing, done bool, failure string) {
	if ended {
		return false, false, "ended-before-limit"
	}
	if !ready || !confirmed || size[0] == 0 || size[1] == 0 {
		return false, false, ""
	}
	if size != [2]int{1920, 1080} {
		return false, false, "decoded-size-not-1080p"
	}
	return true, position >= recheckPlaybackEnd, ""
}

func recheckLoginState(ctx context.Context, c catalog) (loginState, string) {
	data, err := c.request(ctx, apiHost, accountStatusPath, nil, true)
	return accountLoginState(data, err), classifyRecheckAccess(err)
}

func classifyRecheckAccess(err error) string {
	switch {
	case errors.Is(err, catalogHTTPStatus(http.StatusForbidden)):
		return "login-access-denied"
	case errors.Is(err, errSessionUnavailable):
		return "login-profile-unavailable"
	default:
		return ""
	}
}
