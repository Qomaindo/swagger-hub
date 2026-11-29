package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// MaxJSONBody is the body limit for ordinary JSON requests (imports use their own limit).
const MaxJSONBody = 1 << 20

// BindJSON decodes the request body into dst. On failure it writes a 400 (or 413) and returns false.
func BindJSON(c *gin.Context, dst any) bool {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, MaxJSONBody)
	dec := json.NewDecoder(body)
	if err := dec.Decode(dst); err != nil {
		var maxBytes *http.MaxBytesError
		switch {
		case errors.As(err, &maxBytes):
			Error(c, http.StatusRequestEntityTooLarge, CodeTooLarge, "The request body is too large.", nil)
		case errors.Is(err, io.EOF):
			Error(c, http.StatusBadRequest, CodeInvalidJSON, "The request body is empty.", nil)
		default:
			Error(c, http.StatusBadRequest, CodeInvalidJSON, "The request body is not valid JSON.", nil)
		}
		return false
	}
	return true
}
