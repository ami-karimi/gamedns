package web

import (
	"io"
	"net/http"
)

// healthzBody is the complete liveness response. It is a constant on purpose:
// an unauthenticated caller can read it, so it says only that the process is
// serving HTTP. No version, commit, config, database, upstream or listener
// state belongs here.
const healthzBody = `{"status":"ok"}`

// handleHealthz answers GET/HEAD /healthz, the container liveness probe.
//
// It is mounted on the public routing layers rather than in the admin mux so
// a health check never has to know — or learn — the generated admin path, and
// the admin namespace gains no route. HEAD is accepted because a probe may use
// it, and returns the same headers with no body.
//
// Every other verb is refused with an explicit Allow, in the same hand-rolled
// shape as the landing page and the embedded asset handlers.
func (ws *WebServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// no-store is set by withSecurityHeaders as well; repeating it here keeps
	// the handler's own contract true when it is tested or reused directly.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, healthzBody)
}
