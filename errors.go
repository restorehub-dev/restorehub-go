package restorehub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Sentinel errors for errors.Is. An *APIError matches the sentinel for its status
// (and ErrPlan when the body is a plan/limit error).
var (
	ErrBadRequest   = errors.New("restorehub: bad request")
	ErrUnauthorized = errors.New("restorehub: unauthorized")
	ErrForbidden    = errors.New("restorehub: forbidden")
	ErrPlan         = errors.New("restorehub: plan limit")
	ErrNotFound     = errors.New("restorehub: not found")
	ErrConflict     = errors.New("restorehub: conflict")
	ErrRateLimited  = errors.New("restorehub: rate limited")
	ErrServer       = errors.New("restorehub: server error")
)

// PlanLimit is the "limit" object of a plan error.
type PlanLimit struct {
	Name    string   `json:"name"`
	Value   float64  `json:"value"`
	Current *float64 `json:"current,omitempty"`
}

// APIError is returned for every non-2xx response. It carries the whole error envelope.
type APIError struct {
	StatusCode int
	Message    string
	Code       string
	Details    json.RawMessage
	// Scope errors (403).
	RequiredScope string
	YourScopes    []string
	// Plan errors (403/429): PLAN_READ_ONLY, FEATURE_NOT_AVAILABLE, MAX_*_REACHED, cooldowns.
	Plan         string
	PlanSource   string
	RequiredPlan string
	UpgradeURL   string
	Limit        *PlanLimit
	// RetryAfter from the body's retryAfter or the Retry-After header.
	RetryAfter time.Duration
	Body       []byte
	Header     http.Header
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("restorehub: %d %s: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("restorehub: %d: %s", e.StatusCode, e.Message)
}

// IsPlanError reports whether the error is a plan gate, plan limit or cooldown.
func (e *APIError) IsPlanError() bool {
	return e.RequiredPlan != "" || e.UpgradeURL != "" || e.Plan != "" || e.Limit != nil ||
		strings.HasPrefix(e.Code, "MAX_") || e.Code == "PLAN_READ_ONLY" || e.Code == "FEATURE_NOT_AVAILABLE"
}

// Is maps the error onto the package sentinels.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrBadRequest:
		return e.StatusCode == 400
	case ErrUnauthorized:
		return e.StatusCode == 401
	case ErrForbidden:
		return e.StatusCode == 403
	case ErrPlan:
		return e.IsPlanError()
	case ErrNotFound:
		return e.StatusCode == 404
	case ErrConflict:
		return e.StatusCode == 409
	case ErrRateLimited:
		return e.StatusCode == 429
	case ErrServer:
		return e.StatusCode >= 500
	}
	return false
}

// ConnectionError wraps transport failures (DNS, TLS, timeouts).
type ConnectionError struct{ Err error }

func (e *ConnectionError) Error() string { return "restorehub: connection error: " + e.Err.Error() }
func (e *ConnectionError) Unwrap() error { return e.Err }

func newAPIError(resp *http.Response, body []byte) *APIError {
	e := &APIError{StatusCode: resp.StatusCode, Body: body, Header: resp.Header}
	var env struct {
		Error         string          `json:"error"`
		Message       string          `json:"message"`
		Code          string          `json:"code"`
		Details       json.RawMessage `json:"details"`
		RequiredScope string          `json:"requiredScope"`
		YourScopes    []string        `json:"yourScopes"`
		Plan          string          `json:"plan"`
		PlanSource    string          `json:"planSource"`
		RequiredPlan  string          `json:"requiredPlan"`
		UpgradeURL    string          `json:"upgradeUrl"`
		Limit         *PlanLimit      `json:"limit"`
		RetryAfter    *float64        `json:"retryAfter"`
	}
	if json.Unmarshal(body, &env) == nil {
		e.Message, e.Code, e.Details = env.Error, env.Code, env.Details
		if e.Message == "" {
			e.Message = env.Message
		}
		e.RequiredScope, e.YourScopes = env.RequiredScope, env.YourScopes
		e.Plan, e.PlanSource, e.RequiredPlan, e.UpgradeURL, e.Limit = env.Plan, env.PlanSource, env.RequiredPlan, env.UpgradeURL, env.Limit
		if env.RetryAfter != nil {
			e.RetryAfter = time.Duration(*env.RetryAfter * float64(time.Second))
		}
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
	}
	if e.RetryAfter == 0 {
		if s, err := strconv.ParseFloat(resp.Header.Get("Retry-After"), 64); err == nil {
			e.RetryAfter = time.Duration(s * float64(time.Second))
		}
	}
	return e
}
