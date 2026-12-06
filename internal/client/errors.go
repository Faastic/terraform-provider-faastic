// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Stable error codes of the API that the provider branches on (the `code`
// of the error envelope).
const (
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeValidation         = "validation_error"
	CodeUnauthorized       = "unauthorized"
	CodeForbidden          = "forbidden"
	CodeInsufficientCredit = "insufficient_credit"
	// CodeLimitReached is post-pay's spending limit (credit design step 9).
	CodeLimitReached = "limit_reached"
	// Reasons of a 409 on DELETE /services/{id} (platform PR #131): the
	// envelope's code is "conflict", the reason is error.details.reason.
	CodeSubscriptionService   = "subscription_service"
	CodeDeleteProtected       = "delete_protected"
	CodeDomainNotDeletable    = "domain_not_deletable"
	CodeIdempotencyInProgress = "idempotency_key_in_progress"
	// Reasons of a 409 added by platform PR #136.
	CodeManagedByKubernetes = "managed_by_kubernetes"
	CodeNameIsDomain        = "name_is_domain"
	CodeNoStaticIP          = "no_static_ip"
)

// APIError is a non-2xx answer of the API. Transport failures are never an
// APIError: they are returned as "cannot reach <endpoint>: <cause>".
type APIError struct {
	Method, Path string
	// Endpoint is the base URL the request went to.
	Endpoint   string
	Status     int            // HTTP status
	Code       string         // error.code, "" when the server sent none
	Message    string         // error.message; for a non-JSON body: http.StatusText(Status)
	Details    map[string]any // error.details, nil when absent
	RetryAfter time.Duration  // parsed Retry-After header, 0 when absent
}

// Error renders "<METHOD> <path>: <message> (HTTP <status>[, <code>])".
func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %s (HTTP %d", e.Method, e.Path, e.Message, e.Status)
	if e.Code != "" {
		b.WriteString(", ")
		b.WriteString(e.Code)
	}
	b.WriteString(")")
	return b.String()
}

// Reason returns error.details.reason: the platform's ConflictError puts
// the specific cause there and keeps the code "conflict".
func (e *APIError) Reason() string {
	r, _ := e.Details["reason"].(string)
	return r
}

// HasCode reports whether the answer carries code as its error code or its
// details.reason.
func (e *APIError) HasCode(code string) bool {
	return e.Code == code || e.Reason() == code
}

// MissingAreas returns error.details.missingAreas of a 403 for a token that
// lacks a feature area, nil otherwise.
func (e *APIError) MissingAreas() []string {
	raw, ok := e.Details["missingAreas"].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, a := range raw {
		if s, ok := a.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// AsAPIError returns the *APIError in err's chain, if any.
func AsAPIError(err error) (*APIError, bool) {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

// IsNotFound reports whether err is an API answer with status 404.
func IsNotFound(err error) bool {
	ae, ok := AsAPIError(err)
	return ok && ae.Status == http.StatusNotFound
}

// IsConflict reports a 409.
func IsConflict(err error) bool {
	ae, ok := AsAPIError(err)
	return ok && ae.Status == http.StatusConflict
}

// StatusOf returns the HTTP status of an API answer, 0 for any other error.
func StatusOf(err error) int {
	if ae, ok := AsAPIError(err); ok {
		return ae.Status
	}
	return 0
}
