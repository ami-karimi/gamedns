package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// healthzAdminPath is a valid generated path used to prove the liveness
// probe is independent of the hidden namespace. Its exact value is irrelevant
// to the endpoint; what matters is that an admin path is configured at all.
const healthzAdminPath = "a1b2c3d4e5f60718"

// TestHealthzServesLiveness pins the probe contract: GET and HEAD answer 200
// with exactly {"status":"ok"}, JSON, uncacheable. The test also configures
// an admin path so a regression that accidentally mounted the probe inside
// the namespace would fail here.
func TestHealthzServesLiveness(t *testing.T) {
	ws, _, cleanup := setupTestWebServer(t)
	defer cleanup()
	ws.settings.AdminPath = healthzAdminPath
	if got := ws.AdminPath(); got != healthzAdminPath {
		t.Fatalf("AdminPath() = %q, want %q — the test needs a configured namespace", got, healthzAdminPath)
	}
	h := ws.BuildHandler()

	for _, tc := range []struct {
		method string
		body   string
	}{
		{http.MethodGet, `{"status":"ok"}`},
		{http.MethodHead, ""},
	} {
		req := httptest.NewRequest(tc.method, "/healthz", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("%s /healthz = %d, want 200", tc.method, w.Code)
		}
		if got := w.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("%s /healthz Content-Type = %q, want application/json", tc.method, got)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s /healthz Cache-Control = %q, want no-store", tc.method, got)
		}
		if got := w.Body.String(); got != tc.body {
			t.Errorf("%s /healthz body = %q, want %q", tc.method, got, tc.body)
		}
	}

	// The body is a single JSON object with a single key on purpose: no
	// version, config, database, upstream or listener detail is allowed out.
	var payload map[string]any
	if err := json.Unmarshal([]byte(healthzBody), &payload); err != nil {
		t.Fatalf("healthzBody is not JSON: %v", err)
	}
	if len(payload) != 1 || payload["status"] != "ok" {
		t.Errorf("healthzBody = %v, want exactly {\"status\":\"ok\"}", payload)
	}
}

// TestHealthzRefusesNonReadMethods keeps the hand-rolled method guard
// contract: 405 plus an explicit Allow, never a 200 or a redirect.
func TestHealthzRefusesNonReadMethods(t *testing.T) {
	ws, _, cleanup := setupTestWebServer(t)
	defer cleanup()
	ws.settings.AdminPath = healthzAdminPath
	h := ws.BuildHandler()

	for _, method := range []string{
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
	} {
		req := httptest.NewRequest(method, "/healthz", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /healthz = %d, want 405", method, w.Code)
		}
		if got := w.Header().Get("Allow"); got != "GET, HEAD" {
			t.Errorf("%s /healthz Allow = %q, want \"GET, HEAD\"", method, got)
		}
	}
}

// TestHealthzOverTLSPanel drives the handler through a real TLS handshake.
// The panel listener serves the same BuildHandler in both modes, so this is
// the TLS half of the "plain and TLS" requirement rather than a header-only
// simulation.
func TestHealthzOverTLSPanel(t *testing.T) {
	ws, _, cleanup := setupTestWebServer(t)
	defer cleanup()
	ws.settings.AdminPath = healthzAdminPath

	srv := httptest.NewTLSServer(ws.BuildHandler())
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz over TLS: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz over TLS = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /healthz over TLS Cache-Control = %q, want no-store", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /healthz over TLS: %v", err)
	}
	if got := string(body); got != `{"status":"ok"}` {
		t.Errorf("GET /healthz over TLS body = %q, want {\"status\":\"ok\"}", got)
	}
}

// TestHealthzIsServedOnTheDoHListener proves the second listener answers the
// probe without widening its admin surface: the DoH port exists for DoH and
// the public portal, and an /api/ route must stay a bare 404 there.
func TestHealthzIsServedOnTheDoHListener(t *testing.T) {
	ws, _, cleanup := setupTestWebServer(t)
	defer cleanup()
	ws.settings.AdminPath = healthzAdminPath
	h := ws.BuildDoHHandler()

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("GET /healthz on the DoH listener = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != `{"status":"ok"}` {
		t.Errorf("GET /healthz on the DoH listener body = %q, want {\"status\":\"ok\"}", got)
	}

	req = httptest.NewRequest(http.MethodPost, "/healthz", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /healthz on the DoH listener = %d, want 405", w.Code)
	}

	// The DoH listener's allow-list stays narrow: adding /healthz did not
	// make the dashboard API reachable on that port.
	for _, path := range []string{"/api/stats", "/healthz/", "/healthz/extra"} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s on the DoH listener = %d, want 404", path, w.Code)
		}
	}
}

// TestHealthzDoesNotOpenAdjacentRootPaths pins the other half of the routing
// change: only the exact public path is special. Unknown paths still get the
// same bare 404, so the probe cannot become a prefix catch-all.
func TestHealthzDoesNotOpenAdjacentRootPaths(t *testing.T) {
	ws, _, cleanup := setupTestWebServer(t)
	defer cleanup()
	ws.settings.AdminPath = healthzAdminPath
	h := ws.BuildHandler()

	for _, path := range []string{
		"/healthz/",
		"/healthz/extra",
		"/healthzz",
		"/HealthZ",
		"/nope",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, w.Code)
		}
	}
}
