package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// rdpConnectRequest is the request body for starting an RDP connection.
type rdpConnectRequest struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleRDPConnect generates an .rdp file for the client to download and open with mstsc.
func (a *API) handleRDPConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req rdpConnectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jerr(w, 400, "bad request body")
		return
	}
	if req.Host == "" {
		jerr(w, 400, "host required")
		return
	}
	if req.Port <= 0 {
		req.Port = 3389
	}

	lines := []string{
		"full address:s:" + req.Host + ":" + strconv.Itoa(req.Port),
		"username:s:" + req.Username,
		"prompt for credentials:i:0",
		"enablecredsspsupport:i:0",
		"authentication level:i:2",
		"drivebar:i:1",
		"autoreconnection enabled:i:1",
		"use multimon:i:0",
		"span monitors:i:0",
		"desktopwidth:i:1920",
		"desktopheight:i:1080",
		"session bpp:i:32",
		"compression:i:1",
		"keyboardhook:i:2",
		"winposstr:s:0,1,0,0,0,1920,1080",
	}
	rdpContent := strings.Join(lines, "\r\n")

	w.Header().Set("Content-Type", "application/x-rdp")
	w.Header().Set("Content-Disposition", `attachment; filename="connect.rdp"`)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(rdpContent)))
	_, _ = w.Write([]byte(rdpContent))
	log.Printf("RDP connect file generated for %s:%d user=%s", req.Host, req.Port, req.Username)
}

// generateRDPContent builds the .rdp file content.
func generateRDPContent(host string, port int, username string) string {
	if port <= 0 {
		port = 3389
	}
	lines := []string{
		"full address:s:" + host + ":" + strconv.Itoa(port),
		"username:s:" + username,
		"prompt for credentials:i:0",
		"enablecredsspsupport:i:0",
		"authentication level:i:2",
		"drivebar:i:1",
		"autoreconnection enabled:i:1",
		"use multimon:i:0",
		"span monitors:i:0",
		"desktopwidth:i:1920",
		"desktopheight:i:1080",
		"session bpp:i:32",
		"compression:i:1",
		"keyboardhook:i:2",
		"winposstr:s:0,1,0,0,0,1920,1080",
	}
	return strings.Join(lines, "\r\n")
}

// HandleRDPConnect is a package-level helper used by the gateway to serve .rdp files
// without requiring the control API token.
func HandleRDPConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req rdpConnectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request body", http.StatusBadRequest)
		return
	}
	if req.Host == "" {
		http.Error(w, "host required", http.StatusBadRequest)
		return
	}

	rdpContent := generateRDPContent(req.Host, req.Port, req.Username)

	w.Header().Set("Content-Type", "application/x-rdp")
	w.Header().Set("Content-Disposition", `attachment; filename="connect.rdp"`)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(rdpContent)))
	_, _ = w.Write([]byte(rdpContent))
	log.Printf("RDP connect file generated for %s:%d user=%s", req.Host, req.Port, req.Username)
}

