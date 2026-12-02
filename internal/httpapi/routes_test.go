package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestHealthzAndAPINotFound(t *testing.T) {
	webDir := testutil.NewTempWebDir(t, map[string]string{
		"index.html": "<html><body>flo-spa</body></html>",
	})
	router := httpapi.NewRouter(testutil.TestConfig(webDir))

	// GET /healthz
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}
	var health map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode /healthz JSON: %v", err)
	}
	if health["status"] != "ok" {
		t.Fatalf("health status = %q, want ok", health["status"])
	}

	// Unknown /api/* must return JSON 404 and NEVER fall back to index.html.
	for _, target := range []string{"/api", "/api/unknown", "/api/chat"} {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, target, nil)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", target, rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("GET %s content-type = %q, want application/json", target, rec.Header().Get("Content-Type"))
		}
		if strings.Contains(rec.Body.String(), "flo-spa") {
			t.Fatalf("GET %s unexpectedly fell back to index.html", target)
		}
	}
}

func TestStaticAssetsAndSPAFallback(t *testing.T) {
	webDir := testutil.NewTempWebDir(t, map[string]string{
		"index.html":        "<html><body>flo-spa</body></html>",
		"assets/app.js":     "console.log('flo');",
		"assets/app.js.map": `{"version":3}`,
		"server.cjs":        "module.exports = {};",
	})
	router := httpapi.NewRouter(testutil.TestConfig(webDir))

	// Exact static asset served.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log('flo')") {
		t.Fatalf("GET /assets/app.js = %d %q", rec.Code, rec.Body.String())
	}

	// SPA fallback on GET and HEAD.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, "/settings/profile", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /settings/profile status = %d, want 200", method, rec.Code)
		}
		if method == http.MethodGet && !strings.Contains(rec.Body.String(), "flo-spa") {
			t.Fatalf("GET /settings/profile did not return index.html")
		}
	}

	// Non-GET/HEAD returns 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/settings/profile", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST /settings/profile status = %d, want 404", rec.Code)
	}

	// Blocked legacy Express artifacts and reserved /live route.
	blocked := []string{"/server.cjs", "/assets/app.js.map", "/live", "/live/extra", "/../go.mod"}
	for _, p := range blocked {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", p, rec.Code)
		}
	}
}

func TestStaticReturns404WhenIndexMissing(t *testing.T) {
	emptyDir := t.TempDir()
	router := httpapi.NewRouter(testutil.TestConfig(emptyDir))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET / without index.html status = %d, want 404", rec.Code)
	}
}

func TestStaticRejectsSymlinkEscapingWebDir(t *testing.T) {
	outsideDir := t.TempDir()
	secretPath := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("TOP-SECRET-OUTSIDE"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}

	webDir := testutil.NewTempWebDir(t, map[string]string{
		"index.html": "<html><body>flo-spa</body></html>",
	})
	linkPath := filepath.Join(webDir, "escape.txt")
	if err := os.Symlink(secretPath, linkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	router := httpapi.NewRouter(testutil.TestConfig(webDir))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/escape.txt", nil))
	if strings.Contains(rec.Body.String(), "TOP-SECRET-OUTSIDE") {
		t.Fatalf("GET /escape.txt leaked outside symlink target: %q", rec.Body.String())
	}

	// Without index.html, an escaping symlink must return 404.
	noIndexWebDir := t.TempDir()
	if err := os.Symlink(secretPath, filepath.Join(noIndexWebDir, "escape.txt")); err != nil {
		t.Fatalf("create symlink in noIndexWebDir: %v", err)
	}
	noIndexRouter := httpapi.NewRouter(testutil.TestConfig(noIndexWebDir))
	rec = httptest.NewRecorder()
	noIndexRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/escape.txt", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /escape.txt without index.html status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "TOP-SECRET-OUTSIDE") {
		t.Fatalf("GET /escape.txt without index.html leaked outside symlink target")
	}
}
