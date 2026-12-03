package httpapi

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
)

// TestRecoveredPanicReturnsTypedJSON500 guards the middleware ordering: the
// buffered response writer must be installed before gin's recovery middleware
// and flush from a defer, otherwise a panic publishes an empty 200.
func TestRecoveredPanicReturnsTypedJSON500(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	installResponseMiddleware(r)
	r.GET("/api/boom", func(*gin.Context) { panic("boom") })

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/boom", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var body struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"requestId"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode panic body %q: %v", rec.Body.String(), err)
	}
	if body.Error.Code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", body.Error.Code)
	}
	if body.Error.RequestID == "" {
		t.Fatal("error requestId is empty")
	}
	if got := rec.Header().Get("X-Request-Id"); got != body.Error.RequestID {
		t.Fatalf("X-Request-Id = %q, want %q", got, body.Error.RequestID)
	}
}

// TestBufferedWriterReportsWritten guards Written(): a handler that produced no
// body must still report the recorded status, and a written body must report
// the real written state so recovery does not overwrite it.
func TestBufferedWriterReportsWritten(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	installResponseMiddleware(r)
	r.GET("/api/created", func(c *gin.Context) {
		c.Status(http.StatusCreated)
		c.Header("X-Was-Written", boolString(c.Writer.Written()))
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/created", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if got := rec.Header().Get("X-Was-Written"); got != "true" {
		t.Fatalf("Written() = %q during handler, want true", got)
	}
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// TestTrustedProxiesWarningWithoutProxies guards the startup warning: an empty
// FLO_TRUSTED_PROXIES behind a TLS-terminating proxy makes the per-IP PIN
// bucket household-global, so the operator must be told.
func TestTrustedProxiesWarningWithoutProxies(t *testing.T) {
	var buf bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })

	cfg := config.Config{
		WebDir:        t.TempDir(),
		DBPath:        t.TempDir(), // a directory: store.Open fails, which is fine here
		AuthTTL:       time.Hour,
		SecureCookies: true,
	}
	NewRouterWithDeps(cfg, RouterDeps{})
	if !strings.Contains(buf.String(), "FLO_TRUSTED_PROXIES is empty") {
		t.Fatalf("startup log = %q, want a FLO_TRUSTED_PROXIES warning", buf.String())
	}
	if !strings.Contains(buf.String(), "20-failure") {
		t.Fatalf("startup log = %q, want the household-global bucket explanation", buf.String())
	}

	buf.Reset()
	cfg.TrustedProxies = []string{"172.17.0.1"}
	NewRouterWithDeps(cfg, RouterDeps{})
	if strings.Contains(buf.String(), "FLO_TRUSTED_PROXIES is empty") {
		t.Fatalf("startup log = %q, want no warning when proxies are configured", buf.String())
	}
}
