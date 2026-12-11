package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"hyperdns/internal/crypto"
	"hyperdns/internal/database"
	"hyperdns/internal/nodesvc"
	"hyperdns/internal/service"
)

type emptyRules struct{}

func (emptyRules) SnapshotRules() (enabled, proxied, blocked, direct []string) {
	return []string{"Riot Games & Valorant"}, nil, nil, nil
}

type emptyClients struct{}

func (emptyClients) ListClients() ([]database.Client, error) { return nil, nil }

func newNodesTestServer(t *testing.T) (*WebServer, *nodesvc.Service) {
	t.Helper()
	cipher, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Create(filepath.Join(t.TempDir(), "data.db"), cipher)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc, err := nodesvc.New(db, emptyClients{}, emptyRules{}, nodesvc.RelaySettings{Ports: []int{80, 443}})
	if err != nil {
		t.Fatal(err)
	}
	return &WebServer{db: db, nodes: svc}, svc
}

func TestNodeManagementAndAgentFlow(t *testing.T) {
	ws, _ := newNodesTestServer(t)

	// Create a node through the v3 handler.
	create := httptest.NewRequest(http.MethodPost, "/api/v3/nodes",
		bytes.NewReader([]byte(`{"name":"frankfurt","country":"DE","public_ipv4":"203.0.113.10","max_relays":50}`)))
	createRec := httptest.NewRecorder()
	ws.handleNodesV3(createRec, create)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", createRec.Code, createRec.Body.String())
	}
	if strings.Contains(createRec.Body.String(), "token_hash") {
		t.Fatalf("node response leaked a token hash: %s", createRec.Body.String())
	}
	var created struct {
		Node        nodePublic `json:"node"`
		EnrollToken string     `json:"enroll_token"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.EnrollToken == "" {
		t.Fatal("no enrollment token returned")
	}

	// Enroll an agent with the one-time token.
	body, _ := json.Marshal(map[string]string{"token": created.EnrollToken, "agent_version": "3.0.0"})
	enrollRec := httptest.NewRecorder()
	ws.handleAgentAPI(enrollRec, httptest.NewRequest(http.MethodPost, "/agent/v1/enroll", bytes.NewReader(body)))
	if enrollRec.Code != http.StatusOK {
		t.Fatalf("enroll status = %d body=%s", enrollRec.Code, enrollRec.Body.String())
	}
	var enrolled struct {
		NodeID     string `json:"node_id"`
		AgentToken string `json:"agent_token"`
	}
	if err := json.Unmarshal(enrollRec.Body.Bytes(), &enrolled); err != nil {
		t.Fatal(err)
	}
	if enrolled.AgentToken == "" || enrolled.NodeID != created.Node.ID {
		t.Fatalf("enroll response = %+v", enrolled)
	}

	// Heartbeat and snapshot with the bearer token.
	hbBody, _ := json.Marshal(nodesvc.Heartbeat{ActiveRelays: 3, AgentVersion: "3.0.0"})
	hbReq := httptest.NewRequest(http.MethodPost, "/agent/v1/heartbeat", bytes.NewReader(hbBody))
	hbReq.Header.Set("Authorization", "Bearer "+enrolled.AgentToken)
	hbRec := httptest.NewRecorder()
	ws.handleAgentAPI(hbRec, hbReq)
	if hbRec.Code != http.StatusOK {
		t.Fatalf("heartbeat = %d body=%s", hbRec.Code, hbRec.Body.String())
	}

	snapReq := httptest.NewRequest(http.MethodGet, "/agent/v1/snapshot", nil)
	snapReq.Header.Set("Authorization", "Bearer "+enrolled.AgentToken)
	snapRec := httptest.NewRecorder()
	ws.handleAgentAPI(snapRec, snapReq)
	if snapRec.Code != http.StatusOK {
		t.Fatalf("snapshot = %d body=%s", snapRec.Code, snapRec.Body.String())
	}
	var snap nodesvc.Snapshot
	if err := json.Unmarshal(snapRec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Rules.Enabled) != 1 || len(snap.Relay.Ports) != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}

	// Unauthorized snapshot must fail.
	badReq := httptest.NewRequest(http.MethodGet, "/agent/v1/snapshot", nil)
	badReq.Header.Set("Authorization", "Bearer wrong")
	badRec := httptest.NewRecorder()
	ws.handleAgentAPI(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d", badRec.Code)
	}
}

func TestNodesPageIsDataFree(t *testing.T) {
	ws := &WebServer{}
	rec := httptest.NewRecorder()
	ws.handleNodesPage(rec, httptest.NewRequest(http.MethodGet, "/nodes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Exit nodes") {
		t.Fatal("page is missing its title")
	}
	if strings.Contains(body, "/api/v1") {
		t.Fatal("page still depends on /api/v1, which is loopback-gated")
	}
	for _, secret := range []string{"agent_token", "token_hash"} {
		if strings.Contains(body, secret) {
			t.Fatalf("page leaked %q", secret)
		}
	}
}

func TestClientsV3HidesSecrets(t *testing.T) {
	ws, _ := newNodesTestServer(t)
	cs := service.NewClientService(ws.db, false)
	created, err := cs.CreateClient("amir", 0, "2.145.86.129")
	if err != nil {
		t.Fatal(err)
	}
	ws.clients = cs

	rec := httptest.NewRecorder()
	ws.handleClientsV3(rec, httptest.NewRequest(http.MethodGet, "/api/v3/clients", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "amir") || !strings.Contains(body, "2.145.86.129") {
		t.Fatalf("client missing from response: %s", body)
	}
	if strings.Contains(body, created.Token) || (created.RegisterSecret != "" && strings.Contains(body, created.RegisterSecret)) {
		t.Fatalf("clients endpoint leaked a credential: %s", body)
	}
}

func TestRoutesV3(t *testing.T) {
	ws, _ := newNodesTestServer(t)
	route := `{"route":{"id":"de-game","name":"game","pattern":"game.test","country":"DE","mode":"manual","data_path":"direct_to_exit","enabled":true},"rule":""}`
	rec := httptest.NewRecorder()
	ws.handleRoutesV3(rec, httptest.NewRequest(http.MethodPost, "/api/v3/routes", strings.NewReader(route)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("route create = %d body=%s", rec.Code, rec.Body.String())
	}
	listRec := httptest.NewRecorder()
	ws.handleRoutesV3(listRec, httptest.NewRequest(http.MethodGet, "/api/v3/routes", nil))
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "de-game") {
		t.Fatalf("route list = %d body=%s", listRec.Code, listRec.Body.String())
	}
}
