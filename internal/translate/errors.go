package translate

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/raunakiitp/codvian-router/internal/wire"
)

// ---------------------------------------------------------------------------
// Error mapping: provider error shapes preserved through translation.
//
// Each pair keeps its own MapError (declared on the Pair in registry.go;
// there is no central error map). MapError translates an error from the
// To-format (provider) side into the From-format (client) error shape
// without losing the provider's shape: the mapped error reports the
// provider's HTTP status, code/type and message, and wraps the original
// provider error so errors.As recovers it after translation.
// ---------------------------------------------------------------------------

// OpenAIError is the OpenAI API error shape returned to an OpenAI client:
// {"error": {"message":..., "type":..., "code":..., "param":...}}.
// StatusCode is the upstream HTTP status (0 for mid-stream errors).
// Provider wraps the original provider error so errors.As recovers the
// provider's exact shape (status, code/type, message) after the error
// has come through translation.
type OpenAIError struct {
	// StatusCode is the upstream HTTP status, 0 when unknown.
	StatusCode int
	// Type is the OpenAI error taxonomy:
	// invalid_request_error | authentication_error | permission_error
	// | not_found_error | rate_limit_error | server_error.
	Type string
	// Code is the provider-specific error code.
	Code string
	// Param is the OpenAI error param, when known.
	Param string
	// Message is the provider's error message.
	Message string
	// Provider is the wrapped original provider error.
	Provider error
}

// Error implements error.
func (e *OpenAIError) Error() string {
	switch {
	case e.StatusCode != 0 && e.Code != "":
		return fmt.Sprintf("openai error: HTTP %d (%s %s): %s", e.StatusCode, e.Type, e.Code, e.Message)
	case e.StatusCode != 0:
		return fmt.Sprintf("openai error: HTTP %d (%s): %s", e.StatusCode, e.Type, e.Message)
	case e.Code != "":
		return fmt.Sprintf("openai error (%s %s): %s", e.Type, e.Code, e.Message)
	default:
		return fmt.Sprintf("openai error (%s): %s", e.Type, e.Message)
	}
}

// Unwrap returns the original provider error so errors.As recovers the
// provider's shape after translation.
func (e *OpenAIError) Unwrap() error { return e.Provider }

// openaiTypeForStatus maps an HTTP status to the OpenAI error taxonomy.
func openaiTypeForStatus(status int) string {
	switch {
	case status == http.StatusBadRequest: // 400
		return "invalid_request_error"
	case status == http.StatusUnauthorized: // 401
		return "authentication_error"
	case status == http.StatusForbidden: // 403
		return "permission_error"
	case status == http.StatusNotFound: // 404
		return "not_found_error"
	case status == http.StatusTooManyRequests: // 429
		return "rate_limit_error"
	case status >= 500:
		return "server_error"
	}
	return "invalid_request_error"
}

// anthropicToOpenAIType maps an Anthropic error type onto the OpenAI
// error taxonomy. overloaded_error (529 overload) has no OpenAI
// equivalent and becomes server_error.
func anthropicToOpenAIType(t string) string {
	switch t {
	case "invalid_request_error", "not_found_error":
		return t
	case "rate_limit_error":
		return "rate_limit_error"
	case "authentication_error":
		return "authentication_error"
	case "permission_error":
		return "permission_error"
	case "overloaded_error":
		return "server_error"
	}
	return "invalid_request_error"
}

// geminiToOpenAIType maps a Gemini error status onto the OpenAI error
// taxonomy.
func geminiToOpenAIType(status string) string {
	switch status {
	case "INVALID_ARGUMENT", "FAILED_PRECONDITION", "OUT_OF_RANGE":
		return "invalid_request_error"
	case "NOT_FOUND":
		return "not_found_error"
	case "UNAUTHENTICATED":
		return "authentication_error"
	case "PERMISSION_DENIED":
		return "permission_error"
	case "RESOURCE_EXHAUSTED":
		return "rate_limit_error"
	case "UNAVAILABLE", "INTERNAL", "UNKNOWN", "DEADLINE_EXCEEDED":
		return "server_error"
	}
	return "invalid_request_error"
}

// MapAnthropicToOpenAI maps an Anthropic provider error into the OpenAI
// client shape, preserving the provider's status, type and message.
func MapAnthropicToOpenAI(err error) error {
	if err == nil {
		return nil
	}
	var ae *wire.AnthropicError
	if errors.As(err, &ae) {
		return &OpenAIError{
			StatusCode: ae.StatusCode,
			Type:       anthropicToOpenAIType(ae.Type),
			Code:       ae.Type,
			Message:    ae.Message,
			Provider:   ae,
		}
	}
	return err
}

// MapGeminiToOpenAI maps a Gemini provider error into the OpenAI client
// shape, preserving the provider's status, status and message.
func MapGeminiToOpenAI(err error) error {
	if err == nil {
		return nil
	}
	var ge *wire.GeminiError
	if errors.As(err, &ge) {
		return &OpenAIError{
			StatusCode: ge.StatusCode,
			Type:       geminiToOpenAIType(ge.Status),
			Code:       ge.Status,
			Message:    ge.Message,
			Provider:   ge,
		}
	}
	return err
}

// geminiToAnthropicType maps a Gemini error status onto an Anthropic
// error type.
func geminiToAnthropicType(status string) string {
	switch status {
	case "INVALID_ARGUMENT", "FAILED_PRECONDITION", "OUT_OF_RANGE":
		return "invalid_request_error"
	case "NOT_FOUND":
		return "not_found_error"
	case "UNAUTHENTICATED":
		return "authentication_error"
	case "PERMISSION_DENIED":
		return "permission_error"
	case "RESOURCE_EXHAUSTED":
		return "rate_limit_error"
	case "UNAVAILABLE", "INTERNAL", "UNKNOWN", "DEADLINE_EXCEEDED":
		return "overloaded_error"
	}
	return "invalid_request_error"
}

// MapGeminiToAnthropic maps a Gemini provider error into the Anthropic
// client shape (the claude -> gemini pair), preserving the provider's
// status, status and message in the mapped error's fields.
func MapGeminiToAnthropic(err error) error {
	if err == nil {
		return nil
	}
	var ge *wire.GeminiError
	if errors.As(err, &ge) {
		return &wire.AnthropicError{
			StatusCode: ge.StatusCode,
			Type:       geminiToAnthropicType(ge.Status),
			Message:    ge.Message,
			Retryable:  ge.Retryable,
		}
	}
	return err
}

// anthropicToGeminiStatus maps an Anthropic error type onto a Gemini
// error status.
func anthropicToGeminiStatus(t string) string {
	switch t {
	case "invalid_request_error":
		return "INVALID_ARGUMENT"
	case "not_found_error":
		return "NOT_FOUND"
	case "authentication_error":
		return "UNAUTHENTICATED"
	case "permission_error":
		return "PERMISSION_DENIED"
	case "rate_limit_error":
		return "RESOURCE_EXHAUSTED"
	case "overloaded_error":
		return "UNAVAILABLE"
	}
	return "INVALID_ARGUMENT"
}

// MapAnthropicToGemini maps an Anthropic provider error into the Gemini
// client shape (the gemini -> claude pair), preserving the provider's
// status, type and message in the mapped error's fields.
func MapAnthropicToGemini(err error) error {
	if err == nil {
		return nil
	}
	var ae *wire.AnthropicError
	if errors.As(err, &ae) {
		return &wire.GeminiError{
			StatusCode: ae.StatusCode,
			Status:     anthropicToGeminiStatus(ae.Type),
			Message:    ae.Message,
			Retryable:  ae.Retryable,
		}
	}
	return err
}
