package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"hyperdns/internal/nodesvc"
)

// handleAgentAPI serves the exit-agent control surface. It is public by design
// (an agent has no dashboard session) and authenticated by the per-node bearer
// token issued at enrollment. TLS is the deployment's responsibility: the panel
// listener is HTTPS whenever a domain is configured.
func (ws *WebServer) handleAgentAPI(w http.ResponseWriter, r *http.Request) {
	if ws.nodes == nil {
		http.Error(w, "multi-location is not configured", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case "/agent/v1/enroll":
		ws.handleAgentEnroll(w, r)
	case "/agent/v1/heartbeat":
		ws.handleAgentHeartbeat(w, r)
	case "/agent/v1/snapshot":
		ws.handleAgentSnapshot(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (ws *WebServer) handleAgentEnroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Token        string `json:"token"`
		AgentVersion string `json:"agent_version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	rec, agentToken, snap, err := ws.nodes.Enroll(req.Token, req.AgentVersion)
	if err != nil {
		http.Error(w, "enrollment token is invalid or expired", http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"node_id": rec.ID, "agent_token": agentToken, "snapshot": snap,
	})
}

func (ws *WebServer) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := bearerToken(r)
	if token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var hb nodesvc.Heartbeat
	if err := json.NewDecoder(r.Body).Decode(&hb); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	version, err := ws.nodes.Heartbeat(token, hb)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config_version": version})
}

func (ws *WebServer) handleAgentSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := bearerToken(r)
	if token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	snap, err := ws.nodes.SnapshotForAgent(token)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(snap)
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}
