// Package openapi implements an Alibaba Cloud (RPC style) compatible OpenAPI
// server framework and client: Action based routing, V1 signature
// (HMAC-SHA1), parameter binding and the standard error / response envelope.
package openapi

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"
)

// Error is an OpenAPI error. It is serialized as
// {"RequestId":"...","Code":"...","Message":"..."}.
type Error struct {
	Code       string `json:"Code"`
	Message    string `json:"Message"`
	HTTPStatus int    `json:"-"`
	// Retryable hints to clients that the request may succeed if retried.
	Retryable bool `json:"-"`
	// RetryAfter is sent as the Retry-After header (whole seconds) when
	// the caller should wait before retrying.
	RetryAfter int `json:"-"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// NewError builds an error with an explicit code and HTTP status.
func NewError(code string, status int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), HTTPStatus: status}
}

// Common error constructors. Codes follow Alibaba Cloud naming.
func InvalidParameter(format string, args ...any) *Error {
	return NewError("InvalidParameter", http.StatusBadRequest, format, args...)
}

func MissingParameter(name string) *Error {
	return NewError("MissingParameter", http.StatusBadRequest, "The specified parameter %q is not valid: missing", name)
}

func InvalidParameterValue(name, value, reason string) *Error {
	return NewError("InvalidParameter", http.StatusBadRequest,
		"The specified parameter %q is not valid: %q %s", name, value, reason)
}

func Forbidden(format string, args ...any) *Error {
	return NewError("Forbidden", http.StatusForbidden, format, args...)
}

func NotFound(code, format string, args ...any) *Error {
	return NewError(code, http.StatusNotFound, format, args...)
}

func Conflict(code, format string, args ...any) *Error {
	return NewError(code, http.StatusConflict, format, args...)
}

func Throttling(format string, args ...any) *Error {
	e := NewError("Throttling", http.StatusTooManyRequests, format, args...)
	e.Retryable = true
	return e
}

// ThrottlingAfter is the rate limit error: 429 with a Retry-After header of
// at least one second.
func ThrottlingAfter(retryAfter time.Duration) *Error {
	secs := int(math.Ceil(retryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	e := Throttling("The request was throttled. Retry after %d seconds.", secs)
	e.RetryAfter = secs
	return e
}

func InternalError(format string, args ...any) *Error {
	e := NewError("InternalError", http.StatusInternalServerError, format, args...)
	e.Retryable = true
	return e
}

func ServiceUnavailable(format string, args ...any) *Error {
	e := NewError("ServiceUnavailable", http.StatusServiceUnavailable, format, args...)
	e.Retryable = true
	return e
}

// Authentication / signature errors.
func ErrIncompleteSignature(msg string) *Error {
	return NewError("IncompleteSignature", http.StatusBadRequest, "%s", msg)
}
func ErrInvalidAccessKeyID() *Error {
	return NewError("InvalidAccessKeyId.NotFound", http.StatusNotFound, "Specified access key is not found.")
}
func ErrSignatureDoesNotMatch() *Error {
	return NewError("SignatureDoesNotMatch", http.StatusBadRequest, "Specified signature is not matched with our calculation.")
}
func ErrSignatureNonceUsed() *Error {
	return NewError("SignatureNonceUsed", http.StatusBadRequest, "Specified signature nonce was used already.")
}
func ErrTimestampExpired() *Error {
	return NewError("InvalidTimeStamp.Expired", http.StatusBadRequest, "Specified timestamp date is expired.")
}
func ErrInvalidAction(action string) *Error {
	return NewError("InvalidAction.NotFound", http.StatusNotFound, "Specified action is not found: %s", action)
}
func ErrInvalidVersion(v string) *Error {
	return NewError("InvalidVersion", http.StatusBadRequest, "Specified version is not valid: %s", v)
}
func ErrAccessKeyDisabled() *Error {
	return NewError("InvalidAccessKeyId.Disabled", http.StatusForbidden, "Specified access key is disabled.")
}
func ErrTenantDisabled() *Error {
	return NewError("Forbidden.UserAccountDisabled", http.StatusForbidden, "The user account is disabled.")
}

// AsError extracts an *Error from err, or wraps it as an InternalError.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return InternalError("%s", err.Error())
}
