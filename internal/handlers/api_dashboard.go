package handlers

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
)

type dashboardResponse struct {
	Counts        store.DashboardCounts  `json:"counts"`
	RecentImports []store.Import         `json:"recent_imports"`
	TopProjects   []store.ProjectSummary `json:"top_projects"`
}

// GET /dashboard/summary
func (a *API) dashboardSummary(c *gin.Context) {
	ctx := c.Request.Context()
	access := accessFor(auth.CurrentUser(c))
	counts, err := a.store.DashboardCounts(ctx, access)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	imports, err := a.store.ListRecentImports(ctx, access, 10)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	top, err := a.store.TopProjects(ctx, access, 5)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, dashboardResponse{Counts: counts, RecentImports: imports, TopProjects: top})
}

const maxSearchResults = 20

// GET /search?q= finds projects and endpoints. Queries under 2 characters return nothing.
func (a *API) search(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if utf8.RuneCountInString(q) < 2 {
		c.JSON(http.StatusOK, []store.SearchHit{})
		return
	}
	if utf8.RuneCountInString(q) > maxShortText {
		q = string([]rune(q)[:maxShortText])
	}
	hits, err := a.store.Search(c.Request.Context(), accessFor(auth.CurrentUser(c)), q, maxSearchResults)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, hits)
}
