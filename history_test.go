package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStatusHistoryFetchesWrapperHealth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"app": "Vertical RDP INET", "version": "2.11.9809", "status": "ok",
			"timestamp": "2569-11-10T16:07:27+07:00", "uptimeSeconds": 19204,
			"system":   map[string]any{"osVersion": "Windows Server"},
			"service":  map[string]any{"status": "Running", "isRunning": true, "termsrvVersion": "10.0.20348"},
			"wrapper":  map[string]any{"state": "TermWrap", "isInstalled": true, "version": "0.5.0.0"},
			"listener": map[string]any{"isListening": true, "status": "Listening", "port": 3389},
			"settings": map[string]any{"rdpPort": 3389},
		})
	}))
	defer server.Close()

	history := &StatusHistory{
		cfg:    &Store{c: Config{WrapperStatusURL: server.URL}},
		client: server.Client(),
	}
	sample := history.fetch()
	if !sample.Reachable || sample.Error != "" {
		t.Fatalf("fetch failed: %#v", sample)
	}
	if sample.App != "Vertical RDP INET" || sample.WrapperState != "TermWrap" ||
		!sample.ServiceRunning || !sample.ListenerListening || sample.RDPPort != 3389 {
		t.Fatalf("unexpected wrapper sample: %#v", sample)
	}
}

func TestStatusHistoryPersistsAndPrunesSamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status-history.jsonl")
	old := WrapperSample{CapturedAt: time.Now().Add(-48 * time.Hour), Reachable: true}
	current := WrapperSample{CapturedAt: time.Now(), Reachable: true}
	history := &StatusHistory{
		cfg:     &Store{c: Config{HistoryDays: 30}},
		path:    path,
		samples: []WrapperSample{old, current},
	}
	if err := history.SetRetention(1); err != nil {
		t.Fatal(err)
	}
	if got := history.Samples(1); len(got) != 1 || !got[0].CapturedAt.Equal(current.CapturedAt) {
		t.Fatalf("retained samples = %#v, want only current sample", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "\n") != 1 {
		t.Fatalf("history file should contain one retained row, got %q", data)
	}

	reloaded := &StatusHistory{cfg: history.cfg, path: path}
	if err := reloaded.load(); err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Samples(1); len(got) != 1 {
		t.Fatalf("reloaded samples = %d, want 1", len(got))
	}
}

func TestDownsampleHistoryPreservesOutageEdges(t *testing.T) {
	samples := make([]WrapperSample, 5000)
	for i := range samples {
		samples[i] = WrapperSample{
			CapturedAt:        time.Now().Add(time.Duration(i) * time.Second),
			Reachable:         true,
			ServiceRunning:    true,
			ListenerListening: true,
		}
	}
	samples[2200].Reachable = false
	samples[2200].Error = "connection refused"
	got := downsampleHistory(samples, 100)
	if len(got) > 100 {
		t.Fatalf("downsampled %d points, want at most 100", len(got))
	}
	foundOutage := false
	for _, sample := range got {
		foundOutage = foundOutage || !sample.Reachable
	}
	if !foundOutage {
		t.Fatal("downsampled history should preserve the outage marker")
	}
}

func TestManageConsoleIsServedWithoutAPIAuthentication(t *testing.T) {
	cfg := &Store{c: Config{APIToken: "secret"}}
	handler := NewAPI(cfg, NewGateway(cfg))
	request := httptest.NewRequest(http.MethodGet, "/manage/", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "VDI dashboard") {
		t.Fatalf("manage page status = %d, body = %q", response.Code, response.Body.String())
	}
}

func TestSettingsRejectInvalidWrapperURL(t *testing.T) {
	cfg := &Store{c: Config{APIToken: "secret"}}
	api := &API{cfg: cfg, gw: NewGateway(cfg)}
	request := httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(
		`{"wrapper_status_url":"file:///etc/passwd","history_days":30,"max_sessions":5,"token_ttl_minutes":10}`,
	))
	response := httptest.NewRecorder()

	api.updateSettings(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if cfg.Get().WrapperStatusURL != "" {
		t.Fatal("invalid setting should not be saved")
	}
}

func TestCertificateStatusChecksUploadedKeyPair(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "vdi.example.test"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"vdi.example.test"},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(t.TempDir(), "server.crt")
	keyPath := filepath.Join(t.TempDir(), "server.key")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	status := certificateStatus(Config{CertFile: certPath, KeyFile: keyPath})
	if !status.Ready || status.Subject == "" || status.Fingerprint == "" {
		t.Fatalf("valid cert status = %#v", status)
	}

	if err := os.WriteFile(keyPath, []byte("not a private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status := certificateStatus(Config{CertFile: certPath, KeyFile: keyPath}); status.Ready {
		t.Fatal("mismatched certificate/key must not be reported ready")
	}
}
