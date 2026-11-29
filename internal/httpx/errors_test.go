package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/importer"
	"swagger-hub/internal/store"
)

type errResp struct {
	Error ErrorBody `json:"error"`
}

func run(t *testing.T, h gin.HandlerFunc, body string) (*httptest.ResponseRecorder, errResp) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestID())
	r.POST("/", h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
	var resp errResp
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w, resp
}

func TestFromErr(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)

	cases := []struct {
		name      string
		err       error
		status    int
		code      string
		fieldKey  string
		msgSubstr string
	}{
		{"not found", fmt.Errorf("wrap: %w", store.ErrNotFound), 404, CodeNotFound, "", "Not found"},
		{"conflict email", &store.ConflictError{Constraint: "users_email_key"}, 409, CodeConflict, "email", "email is already in use"},
		{"conflict env", &store.ConflictError{Constraint: "project_environments_project_id_env_name_key"}, 409, CodeConflict, "env_name", "environment name"},
		{"conflict unknown", &store.ConflictError{Constraint: "other"}, 409, CodeConflict, "", "already exists"},
		{"last env", store.ErrLastEnvironment, 400, CodeValidation, "", "at least one environment"},
		{"too large", importer.ErrTooLarge, 413, CodeTooLarge, "", "25 MB"},
		{"max bytes", &http.MaxBytesError{Limit: 10}, 413, CodeTooLarge, "", "25 MB"},
		{"invalid json", fmt.Errorf("%w at line 3", importer.ErrInvalidJSON), 422, CodeUnprocessable, "", "line 3"},
		{"unknown format", importer.ErrUnknownFormat, 422, CodeUnprocessable, "", "unrecognized format"},
		{"internal", errors.New("pq: secret table details"), 500, CodeInternal, "", "Something went wrong"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, resp := run(t, func(c *gin.Context) { FromErr(c, tc.err) }, "")
			if w.Code != tc.status || resp.Error.Code != tc.code || !strings.Contains(resp.Error.Message, tc.msgSubstr) {
				t.Fatalf("got %d %+v", w.Code, resp.Error)
			}
			if tc.fieldKey != "" && resp.Error.Fields[tc.fieldKey] == "" {
				t.Errorf("missing field %q: %+v", tc.fieldKey, resp.Error.Fields)
			}
		})
	}

	// Internal errors are logged with the request ID but not exposed.
	w, resp := run(t, func(c *gin.Context) { FromErr(c, errors.New("db exploded")) }, "")
	if strings.Contains(w.Body.String(), "db exploded") {
		t.Error("internal error details leaked to the client")
	}
	if resp.Error.RequestID == "" || !strings.Contains(logs.String(), "db exploded") || !strings.Contains(logs.String(), resp.Error.RequestID) {
		t.Errorf("internal error not logged with request id; logs: %s", logs.String())
	}
}

func TestValidationAndBindJSON(t *testing.T) {
	type in struct {
		Name string `json:"name"`
	}
	handler := func(c *gin.Context) {
		var v in
		if !BindJSON(c, &v) {
			return
		}
		fields := FieldErrors{}
		if v.Name == "" {
			fields.Add("name", "Name is required.")
			fields.Add("name", "ignored second message")
		}
		if len(fields) > 0 {
			Validation(c, fields)
			return
		}
		c.JSON(200, v)
	}

	if w, _ := run(t, handler, `{"name":"ok"}`); w.Code != 200 {
		t.Errorf("valid body = %d", w.Code)
	}
	if w, resp := run(t, handler, `{"name":""}`); w.Code != 400 || resp.Error.Code != CodeValidation || resp.Error.Fields["name"] != "Name is required." {
		t.Errorf("validation = %d %+v", w.Code, resp.Error)
	}
	if w, resp := run(t, handler, `{bad`); w.Code != 400 || resp.Error.Code != CodeInvalidJSON {
		t.Errorf("bad json = %d %+v", w.Code, resp.Error)
	}
	if w, resp := run(t, handler, ``); w.Code != 400 || !strings.Contains(resp.Error.Message, "empty") {
		t.Errorf("empty body = %d %+v", w.Code, resp.Error)
	}
	big := `{"name":"` + strings.Repeat("x", MaxJSONBody) + `"}`
	if w, resp := run(t, handler, big); w.Code != 413 || resp.Error.Code != CodeTooLarge {
		t.Errorf("big body = %d %+v", w.Code, resp.Error)
	}
}
