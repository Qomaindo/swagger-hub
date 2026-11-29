package handlers

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/store"
	"swagger-hub/seed"
)

func TestSampleDownloads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := NewRouter(Deps{
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    auth.New(testJWTSecret, (*store.Store)(nil), false),
		Samples: seed.Samples,
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/samples/core-payment.postman.json", nil))
	if w.Code != 200 || w.Header().Get("Content-Disposition") != `attachment; filename="core-payment.postman.json"` || !json.Valid(w.Body.Bytes()) {
		t.Errorf("sample = %d %q valid=%v", w.Code, w.Header().Get("Content-Disposition"), json.Valid(w.Body.Bytes()))
	}

	for _, path := range []string{"/samples/missing.json", "/samples/..%2Fseed.go", "/samples/seed.go", "/samples/.."} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, w.Code)
		}
	}
}
