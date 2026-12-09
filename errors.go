package hangui

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Error codes. The first group comes from the server (contracts.md §6), the
// second from the SDK itself (§11.4, §11.6). A server may send a code this
// SDK does not know; it still arrives as an *Error with that Code.
const (
	CodeInternal         = "internal"
	CodeUsage            = "usage"
	CodeNotFound         = "not_found"
	CodeAmbiguous        = "ambiguous"
	CodeUnsupported      = "unsupported"
	CodePermissionDenied = "permission_denied"
	CodeTimeout          = "timeout"
	CodeStale            = "stale"
	CodeDisabled         = "disabled"
	CodePortInUse        = "port_in_use"
	CodeForbidden        = "forbidden"

	CodeNotRunning        = "not_running"
	CodeProtocolMismatch  = "protocol_mismatch"
	CodeServerStartFailed = "server_start_failed"
	CodeBinaryNotFound    = "binary_not_found"
	CodeDownloadFailed    = "download_failed"
)

// Sentinels for errors.Is: errors.Is(err, hangui.ErrNotFound) is true for
// any *Error whose Code is "not_found".
var (
	ErrInternal         = &Error{Code: CodeInternal}
	ErrUsage            = &Error{Code: CodeUsage}
	ErrNotFound         = &Error{Code: CodeNotFound}
	ErrAmbiguous        = &Error{Code: CodeAmbiguous}
	ErrUnsupported      = &Error{Code: CodeUnsupported}
	ErrPermissionDenied = &Error{Code: CodePermissionDenied}
	ErrTimeout          = &Error{Code: CodeTimeout}
	ErrStale            = &Error{Code: CodeStale}
	ErrDisabled         = &Error{Code: CodeDisabled}
	ErrPortInUse        = &Error{Code: CodePortInUse}
	ErrForbidden        = &Error{Code: CodeForbidden}

	ErrNotRunning        = &Error{Code: CodeNotRunning}
	ErrProtocolMismatch  = &Error{Code: CodeProtocolMismatch}
	ErrServerStartFailed = &Error{Code: CodeServerStartFailed}
	ErrBinaryNotFound    = &Error{Code: CodeBinaryNotFound}
	ErrDownloadFailed    = &Error{Code: CodeDownloadFailed}
)

// Error is every error the server or the SDK reports (contracts.md §6,
// §11.4). Its text carries Fix, Candidates and Cause, because the reader is
// often an AI fixing a test.
type Error struct {
	// Code is a contracts.md §6 code or an SDK code (Code* constants).
	Code string
	// Message says what happened.
	Message string
	// Fix, when set, says what to do about it.
	Fix string
	// Candidates lists the matches of an ambiguous selector (§5 paths).
	Candidates []string
	// Cause is the last error before a timeout, or what failed in a download.
	Cause *Error
	// Status is the HTTP status of a server error (0 for SDK errors).
	Status int
	// Err is the underlying Go error of an SDK error, if any.
	Err error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Code)
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	if e.Fix != "" {
		b.WriteString("\n  fix: ")
		b.WriteString(e.Fix)
	}
	if len(e.Candidates) > 0 {
		b.WriteString("\n  candidates:")
		for _, c := range e.Candidates {
			b.WriteString("\n    ")
			b.WriteString(c)
		}
	}
	if e.Cause != nil {
		b.WriteString("\n  cause: ")
		b.WriteString(strings.ReplaceAll(e.Cause.Error(), "\n", "\n  "))
	}
	return b.String()
}

// Is matches by Code: errors.Is(err, hangui.ErrTimeout).
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// Unwrap returns the underlying Go error of an SDK error.
func (e *Error) Unwrap() error { return e.Err }

// wireError is the §6 error body.
type wireError struct {
	Error      string          `json:"error"`
	Message    string          `json:"message"`
	Fix        string          `json:"fix"`
	Candidates []string        `json:"candidates"`
	Cause      json.RawMessage `json:"cause"`
}

func (w *wireError) toError(status int) *Error {
	e := &Error{Code: w.Error, Message: w.Message, Fix: w.Fix, Candidates: w.Candidates, Status: status}
	if c := parseCause(w.Cause); c != nil {
		e.Cause = c
	}
	return e
}

// parseCause accepts a §6 error object or a bare code string.
func parseCause(raw json.RawMessage) *Error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return &Error{Code: s}
	}
	var w wireError
	if json.Unmarshal(raw, &w) == nil && w.Error != "" {
		return w.toError(0)
	}
	return &Error{Code: CodeInternal, Message: string(raw)}
}

// parseErrorBody turns an HTTP error response into an *Error.
func parseErrorBody(status int, body []byte) *Error {
	var w wireError
	if json.Unmarshal(body, &w) == nil && w.Error != "" {
		return w.toError(status)
	}
	msg := strings.TrimSpace(string(body))
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	return &Error{Code: CodeInternal, Status: status,
		Message: fmt.Sprintf("HTTP %d with a body that is not a hangui error: %s", status, msg)}
}

func sdkError(code, msg, fix string, err error) *Error {
	return &Error{Code: code, Message: msg, Fix: fix, Err: err}
}
