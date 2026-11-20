package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebLoginRejectsCrossOriginRequest(t *testing.T) {
	g := &Gateway{}
	req := httptest.NewRequest(http.MethodPost, "/jet/login", strings.NewReader(`{"username":"user","password":"password"}`))
	req.Host = "rdp.example:8443"
	req.Header.Set("Origin", "https://attacker.example:8443")
	res := httptest.NewRecorder()

	g.webLogin(res, req)

	if res.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusForbidden)
	}
}

func TestWebLoginRequiresCredentials(t *testing.T) {
	g := &Gateway{}
	req := httptest.NewRequest(http.MethodPost, "/jet/login", strings.NewReader(`{}`))
	res := httptest.NewRecorder()

	g.webLogin(res, req)

	if res.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusBadRequest)
	}
}

func TestManagePageDoesNotExposeRDPEnableDisableActions(t *testing.T) {
	page, err := fs.ReadFile(manageFS, "web/manage/index.html")
	if err != nil {
		t.Fatal(err)
	}
	content := string(page)
	for _, action := range []string{`data-action="rdp/enable"`, `data-action="rdp/disable"`} {
		if strings.Contains(content, action) {
			t.Errorf("manage page unexpectedly contains %s", action)
		}
	}
}

func TestUIInstalledChecksEmbeddedClientAssets(t *testing.T) {
	if !uiInstalled() {
		t.Fatal("embedded web client assets are incomplete")
	}
}

func TestGatewayUnifiedRoutes(t *testing.T) {
	cfg := &Store{c: Config{WebPort: 8443, APIToken: "testtoken"}}
	gw := NewGateway(cfg)

	// Test GET /rdp serves direct RDP login page
	reqRDP := httptest.NewRequest(http.MethodGet, "/rdp", nil)
	recRDP := httptest.NewRecorder()
	gw.rdpLoginPage(recRDP, reqRDP)
	if recRDP.Code != http.StatusOK {
		t.Fatalf("/rdp status = %d, want 200", recRDP.Code)
	}
	if !strings.Contains(recRDP.Body.String(), "Direct RDP Access") && !strings.Contains(recRDP.Body.String(), "Remote Desktop") {
		t.Fatalf("/rdp body does not contain expected title: %s", recRDP.Body.String()[:100])
	}

	// Test GET /api/manage/stats returns real machine stats
	reqStats := httptest.NewRequest(http.MethodGet, "/api/manage/stats", nil)
	recStats := httptest.NewRecorder()
	gw.manageStats(recStats, reqStats)
	if recStats.Code != http.StatusOK {
		t.Fatalf("/api/manage/stats status = %d, want 200", recStats.Code)
	}
	bodyStats := recStats.Body.String()
	if !strings.Contains(bodyStats, "hostname") || !strings.Contains(bodyStats, "disk_used_gb") || !strings.Contains(bodyStats, "cpu_percent") {
		t.Fatalf("/api/manage/stats missing required metrics: %s", bodyStats)
	}

	// Test GET /api/manage/nodes returns local node
	reqNodes := httptest.NewRequest(http.MethodGet, "/api/manage/nodes", nil)
	recNodes := httptest.NewRecorder()
	gw.manageNodesGet(recNodes, reqNodes)
	if recNodes.Code != http.StatusOK {
		t.Fatalf("/api/manage/nodes status = %d, want 200", recNodes.Code)
	}
	// Test GET /api/manage/node-stats returns local node stats with sessions_list
	reqNodeStats := httptest.NewRequest(http.MethodGet, "/api/manage/node-stats?node=local", nil)
	recNodeStats := httptest.NewRecorder()
	gw.manageNodeStats(recNodeStats, reqNodeStats)
	if recNodeStats.Code != http.StatusOK {
		t.Fatalf("/api/manage/node-stats status = %d, want 200", recNodeStats.Code)
	}
	if !strings.Contains(recNodeStats.Body.String(), "sessions_list") {
		t.Fatalf("/api/manage/node-stats missing sessions_list: %s", recNodeStats.Body.String())
	}
}
