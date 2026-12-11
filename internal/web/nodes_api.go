package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"hyperdns/internal/database"
	"hyperdns/internal/httpx"
	"hyperdns/internal/node"
	"hyperdns/internal/routing"
)

// nodePublic is the API shape of a node. The stored record also carries the
// agent/enrollment token hashes; those never leave the process.
type nodePublic struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Country       string      `json:"country"`
	PublicIPv4    string      `json:"public_ipv4"`
	MaxRelays     int         `json:"max_relays"`
	Status        string      `json:"status"`
	AgentVersion  string      `json:"agent_version,omitempty"`
	ConfigVersion uint64      `json:"config_version"`
	Health        node.Health `json:"health"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

func publicNode(r database.NodeRecord) nodePublic {
	return nodePublic{
		ID: r.ID, Name: r.Name, Country: r.Country, PublicIPv4: r.PublicIPv4,
		MaxRelays: r.MaxRelays, Status: r.Status, AgentVersion: r.AgentVersion,
		ConfigVersion: r.ConfigVersion, Health: r.Health,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// requireAPIv3 accepts a dashboard session or the master REST key. The key is
// what a Laravel job uses; the session is what the panel uses. Both are held to
// the same permanent-token comparison.
func (ws *WebServer) requireAPIv3(next http.HandlerFunc) http.HandlerFunc {
	return ws.authGateWith(ws.tokenAuthorizedWithMasterKey, next, false)
}

func (ws *WebServer) nodesReady(w http.ResponseWriter) bool {
	if ws.nodes == nil {
		httpx.WriteJSONError(w, http.StatusServiceUnavailable, "multi-location is not configured")
		return false
	}
	return true
}

// handleClientsV3 lists subscribers for the Infrastructure console without
// going through /api/v1. That router refuses non-loopback callers when
// api_bind is 127.0.0.1 (the shipped default), so a browser on the operator's
// machine got 403 and a Promise.all page rendered nothing. This endpoint uses
// the same session/master-key gate as the rest of v3 and never returns tokens
// or registration secrets.
func (ws *WebServer) handleClientsV3(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.WriteMethodNotAllowed(w, "GET")
		return
	}
	if ws.clients == nil {
		httpx.WriteJSONError(w, http.StatusServiceUnavailable, "clients are not configured")
		return
	}
	clients, err := ws.clients.ListClients()
	if err != nil {
		httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type clientView struct {
		ID             string    `json:"id"`
		Name           string    `json:"name"`
		AllowedIPs     []string  `json:"allowed_ips"`
		Enabled        bool      `json:"enabled"`
		CustomPolicies []string  `json:"custom_policies,omitempty"`
		ExpiresAt      time.Time `json:"expires_at"`
	}
	out := make([]clientView, 0, len(clients))
	for _, c := range clients {
		out = append(out, clientView{
			ID: c.ID, Name: c.Name, AllowedIPs: c.AllowedIPs, Enabled: c.Enabled,
			CustomPolicies: c.CustomPolicies, ExpiresAt: c.ExpiresAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": out})
}

func (ws *WebServer) handleNodesV3(w http.ResponseWriter, r *http.Request) {
	if !ws.nodesReady(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		records, err := ws.nodes.ListNodes()
		if err != nil {
			httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]nodePublic, 0, len(records))
		for _, rec := range records {
			out = append(out, publicNode(rec))
		}
		writeJSON(w, http.StatusOK, map[string]any{"nodes": out})
	case http.MethodPost:
		var req struct {
			Name       string `json:"name"`
			Country    string `json:"country"`
			PublicIPv4 string `json:"public_ipv4"`
			MaxRelays  int    `json:"max_relays"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		rec, token, err := ws.nodes.CreateNode(req.Name, req.Country, req.PublicIPv4, req.MaxRelays)
		if err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"node": publicNode(rec), "enroll_token": token})
	default:
		httpx.WriteMethodNotAllowed(w, "GET, POST")
	}
}

func (ws *WebServer) handleNodeItemV3(w http.ResponseWriter, r *http.Request) {
	if !ws.nodesReady(w) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v3/nodes/")
	id = strings.Trim(id, "/")
	if id == "" || strings.Contains(id, "/") {
		httpx.WriteJSONError(w, http.StatusNotFound, "node not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		rec, err := ws.db.GetNode(id)
		if err != nil {
			httpx.WriteJSONError(w, http.StatusNotFound, "node not found")
			return
		}
		writeJSON(w, http.StatusOK, publicNode(*rec))
	case http.MethodPatch:
		var req struct {
			Status     *string `json:"status"`
			Name       *string `json:"name"`
			Country    *string `json:"country"`
			PublicIPv4 *string `json:"public_ipv4"`
			MaxRelays  *int    `json:"max_relays"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		var name, country, ip, status string
		if req.Name != nil {
			name = *req.Name
		}
		if req.Country != nil {
			country = *req.Country
		}
		if req.PublicIPv4 != nil {
			ip = *req.PublicIPv4
		}
		if req.Status != nil {
			status = *req.Status
		}
		maxRelays := -1
		if req.MaxRelays != nil {
			maxRelays = *req.MaxRelays
		}
		if err := ws.nodes.UpdateNode(id, name, country, ip, maxRelays, status); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		rec, err := ws.db.GetNode(id)
		if err != nil {
			httpx.WriteJSONError(w, http.StatusNotFound, "node not found")
			return
		}
		writeJSON(w, http.StatusOK, publicNode(*rec))
	case http.MethodDelete:
		if err := ws.nodes.DeleteNode(id); err != nil {
			httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		httpx.WriteMethodNotAllowed(w, "GET, PATCH, DELETE")
	}
}

func (ws *WebServer) handleRoutesV3(w http.ResponseWriter, r *http.Request) {
	if !ws.nodesReady(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		records, err := ws.db.ListRoutes()
		if err != nil {
			httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"routes": records})
	case http.MethodPost:
		var rec database.RouteRecord
		if err := json.NewDecoder(r.Body).Decode(&rec); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if err := ws.db.PutRoute(rec); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := ws.nodes.Reload(); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if rec.Route.Pattern != "" && rec.Route.Action == "" {
			rec.Route.Action = routing.ActionProxy
		}
		writeJSON(w, http.StatusCreated, rec)
	default:
		httpx.WriteMethodNotAllowed(w, "GET, POST")
	}
}

func (ws *WebServer) handleRouteItemV3(w http.ResponseWriter, r *http.Request) {
	if !ws.nodesReady(w) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v3/routes/")
	id = strings.Trim(id, "/")
	if id == "" {
		httpx.WriteJSONError(w, http.StatusNotFound, "route not found")
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var rec database.RouteRecord
		if err := json.NewDecoder(r.Body).Decode(&rec); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if rec.Route.ID == "" {
			rec.Route.ID = id
		}
		if rec.Route.ID != id {
			httpx.WriteJSONError(w, http.StatusBadRequest, "route id in body does not match the path")
			return
		}
		if err := ws.db.PutRoute(rec); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := ws.nodes.Reload(); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if rec.Route.Pattern != "" && rec.Route.Action == "" {
			rec.Route.Action = routing.ActionProxy
		}
		writeJSON(w, http.StatusOK, rec)
	case http.MethodDelete:
		if err := ws.db.DeleteRoute(id); err != nil {
			httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := ws.nodes.Reload(); err != nil {
			httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		httpx.WriteMethodNotAllowed(w, "PATCH, DELETE")
	}
}

func (ws *WebServer) handleClientRoutingV3(w http.ResponseWriter, r *http.Request) {
	if !ws.nodesReady(w) {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v3/clients/")
	if strings.Trim(rest, "/") == "routing" {
		if r.Method != http.MethodGet {
			httpx.WriteMethodNotAllowed(w, "GET")
			return
		}
		records, err := ws.db.ListClientRoutes()
		if err != nil {
			httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"routes": records})
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || parts[1] != "routing" || parts[0] == "" {
		httpx.WriteJSONError(w, http.StatusNotFound, "not found")
		return
	}
	clientID := parts[0]
	if ws.clients != nil {
		if _, err := ws.clients.GetClient(clientID); err != nil {
			httpx.WriteJSONError(w, http.StatusNotFound, "client not found")
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		cr, ok := ws.nodes.ClientRoute(clientID)
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{"client_id": clientID, "mode": "auto"})
			return
		}
		writeJSON(w, http.StatusOK, cr)
	case http.MethodPut:
		var cr database.ClientRouteRecord
		if err := json.NewDecoder(r.Body).Decode(&cr); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		cr.ClientID = clientID
		if err := ws.nodes.SetClientRoute(cr); err != nil {
			httpx.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if saved, ok := ws.nodes.ClientRoute(clientID); ok {
			writeJSON(w, http.StatusOK, saved)
			return
		}
		writeJSON(w, http.StatusOK, cr)
	case http.MethodDelete:
		if err := ws.nodes.DeleteClientRoute(clientID); err != nil {
			httpx.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		httpx.WriteMethodNotAllowed(w, "GET, PUT, DELETE")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
