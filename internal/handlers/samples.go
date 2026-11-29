package handlers

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// sampleFile serves GET /samples/:file from the embedded sample documents as a download.
// It is public so the login-free README link and the import modal can both use it.
func sampleFile(samples fs.FS) gin.HandlerFunc {
	return func(c *gin.Context) {
		name := c.Param("file")
		if samples == nil || !strings.HasSuffix(name, ".json") || !fs.ValidPath(name) || strings.ContainsAny(name, `/\`) {
			c.String(http.StatusNotFound, "404 page not found")
			return
		}
		data, err := fs.ReadFile(samples, name)
		if err != nil {
			c.String(http.StatusNotFound, "404 page not found")
			return
		}
		c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
		c.Data(http.StatusOK, "application/json; charset=utf-8", data)
	}
}
