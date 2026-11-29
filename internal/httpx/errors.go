package httpx

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/importer"
	"swagger-hub/internal/store"
)

// Error codes used in API error responses.
const (
	CodeValidation    = "validation_failed"
	CodeInvalidJSON   = "invalid_json"
	CodeUnauthorized  = "unauthorized"
	CodeForbidden     = "forbidden"
	CodeNotFound      = "not_found"
	CodeConflict      = "conflict"
	CodeTooLarge      = "too_large"
	CodeUnprocessable = "unprocessable"
	CodeRateLimited   = "rate_limited"
	CodeInternal      = "internal"
)

// ErrorBody is the "error" object of every API error response:
// {"error":{"code":"...","message":"...","fields":{"email":"..."}}}
type ErrorBody struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Fields    map[string]string `json:"fields,omitempty"`
	RequestID string            `json:"request_id,omitempty"`
}

// Error aborts the request with an API error.
func Error(c *gin.Context, status int, code, message string, fields map[string]string) {
	c.AbortWithStatusJSON(status, gin.H{"error": ErrorBody{Code: code, Message: message, Fields: fields}})
}

// FieldErrors collects per-field validation messages.
type FieldErrors map[string]string

// Add records the first message for a field.
func (f FieldErrors) Add(field, message string) {
	if _, exists := f[field]; !exists {
		f[field] = message
	}
}

// Validation aborts with 400 and the field messages.
func Validation(c *gin.Context, fields FieldErrors) {
	Error(c, http.StatusBadRequest, CodeValidation, "Please fix the highlighted fields.", fields)
}

// FromErr maps a domain error to an API error. Unknown errors are logged with the request ID
// and returned as a generic 500 so internal details never reach the client.
func FromErr(c *gin.Context, err error) {
	var conflict *store.ConflictError
	var maxBytes *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrNotFound):
		Error(c, http.StatusNotFound, CodeNotFound, "Not found.", nil)
	case errors.As(err, &conflict):
		var fields map[string]string
		msg := "This already exists."
		if f := conflict.Field(); f != "" {
			fields = map[string]string{f: "Already in use."}
			msg = "That " + conflictLabel(f) + " is already in use."
		}
		Error(c, http.StatusConflict, CodeConflict, msg, fields)
	case errors.Is(err, store.ErrLastEnvironment):
		Error(c, http.StatusBadRequest, CodeValidation, "A project must keep at least one environment.", nil)
	case errors.Is(err, importer.ErrTooLarge), errors.As(err, &maxBytes):
		Error(c, http.StatusRequestEntityTooLarge, CodeTooLarge, "The file is larger than 25 MB.", nil)
	case errors.Is(err, importer.ErrInvalidJSON), errors.Is(err, importer.ErrUnknownFormat), errors.Is(err, importer.ErrNotEnvironment):
		Error(c, http.StatusUnprocessableEntity, CodeUnprocessable, err.Error(), nil)
	default:
		id := GetRequestID(c)
		slog.Default().ErrorContext(c.Request.Context(), "request failed",
			"id", id, "method", c.Request.Method, "path", c.Request.URL.Path, "err", err)
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": ErrorBody{
			Code: CodeInternal, Message: "Something went wrong. Please try again.", RequestID: id,
		}})
	}
}

func conflictLabel(field string) string {
	switch field {
	case "env_name":
		return "environment name"
	default:
		return field
	}
}
