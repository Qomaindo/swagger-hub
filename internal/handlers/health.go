package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/store"
)

// GET /healthz answers 503 when the database does not, so a load balancer stops sending traffic
// to a server that can only show errors. The database error itself is never included.
func healthz(st *store.Store, log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if st == nil {
			c.JSON(http.StatusOK, gin.H{"ok": true})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := st.Ping(ctx); err != nil {
			log.Error("health check: database unreachable", "err", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false, "database": "unreachable"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "database": "ok"})
	}
}
