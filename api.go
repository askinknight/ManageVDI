package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type API struct {
	cfg     *Store
	gw      *Gateway
	history *StatusHistory
}

func NewAPI(c *Store, g *Gateway, histories ...*StatusHistory) http.Handler {
	a := &API{cfg: c, gw: g}
	if len(histories) > 0 {
		a.history = histories[0]
	}

	pm := http.NewServeMux()
	pm.HandleFunc("GET /api/v1/status", a.status)
	pm.HandleFunc("GET /api/v1/history", a.statusHistory)
	pm.HandleFunc("GET /api/v1/settings", a.settings)
	pm.HandleFunc("PUT /api/v1/settings", a.updateSettings)
	pm.HandleFunc("POST /api/v1/web/certificate", a.uploadCertificate)
	pm.HandleFunc("DELETE /api/v1/web/certificate", a.clearCertificate)

	pm.HandleFunc("POST /api/v1/web/enable", a.webSet(true))
	pm.HandleFunc("POST /api/v1/web/disable", a.webSet(false))
	pm.HandleFunc("PUT /api/v1/web/port", a.webPort)
	pm.HandleFunc("PUT /api/v1/web/allowlist", a.webAllow)
	pm.HandleFunc("PUT /api/v1/web/limits", a.webLimits)
	pm.HandleFunc("POST /api/v1/web/token", a.webToken)
	pm.HandleFunc("GET /api/v1/web/sessions", a.webSessions)
	pm.HandleFunc("DELETE /api/v1/web/sessions/{id}", a.webKill)

	pm.HandleFunc("POST /api/v1/rdp/enable", a.rdpSet(true))
	pm.HandleFunc("POST /api/v1/rdp/disable", a.rdpSet(false))
	pm.HandleFunc("PUT /api/v1/rdp/port", a.rdpPort)
	pm.HandleFunc("PUT /api/v1/rdp/nla", a.rdpNLA)
	pm.HandleFunc("POST /api/v1/rdp/restart-service", a.rdpRestart)

	pm.HandleFunc("GET /api/v1/sessions", a.sessions)
	pm.HandleFunc("POST /api/v1/sessions/{id}/logoff", a.logoff)

	pm.HandleFunc("GET /api/v1/users", a.users)
	pm.HandleFunc("POST /api/v1/users", a.userAdd)
	pm.HandleFunc("DELETE /api/v1/users/{name}", a.userDel)

	pm.HandleFunc("POST /api/v1/token/rotate", a.rotate)

	root := http.NewServeMux()
	root.Handle("/manage/", http.StripPrefix("/manage/", manageHandler()))
	root.Handle("/", a.auth(pm))
	return root
}

func (a *API) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(t), []byte(a.cfg.Get().APIToken)) != 1 {
			jerr(w, 401, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func jout(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func jerr(w http.ResponseWriter, code int, msg string) {
	jout(w, code, map[string]string{"error": msg})
}
func jin(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) }

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	c := a.cfg.Get()
	host, _ := os.Hostname()
	cert := certificateStatus(c)
	jout(w, 200, map[string]any{
		"web": map[string]any{
			"enabled": c.WebEnabled, "running": a.gw.Running(), "bind": c.WebBind, "port": c.WebPort,
			"allowed_cidrs": c.AllowedCIDRs, "max_sessions": c.MaxSessions, "token_ttl_minutes": c.TokenTTLMinutes,
			"active_sessions": len(a.gw.Sessions()), "rdp_target": c.RDPTarget,
			"ui_installed": uiInstalled(), "url": fmt.Sprintf("https://%s:%d/", host, c.WebPort),
			"certificate": cert,
		},
		"rdp": map[string]any{"enabled": RDPEnabled(), "port": RDPPort(), "nla": NLAEnabled()},
	})
}

func (a *API) settings(w http.ResponseWriter, r *http.Request) {
	c := a.cfg.Get()
	jout(w, http.StatusOK, map[string]any{
		"wrapper_status_url": c.WrapperStatusURL,
		"history_days":       c.HistoryDays,
		"sampling_seconds":   int(historySampleInterval.Seconds()),
		"web_port":           c.WebPort,
		"rdp_port":           RDPPort(),
		"allowed_cidrs":      c.AllowedCIDRs,
		"max_sessions":       c.MaxSessions,
		"token_ttl_minutes":  c.TokenTTLMinutes,
		"certificate":        certificateStatus(c),
	})
}

func (a *API) updateSettings(w http.ResponseWriter, r *http.Request) {
	var b struct {
		WrapperStatusURL string   `json:"wrapper_status_url"`
		HistoryDays      int      `json:"history_days"`
		AllowedCIDRs     []string `json:"allowed_cidrs"`
		MaxSessions      int      `json:"max_sessions"`
		TokenTTLMinutes  int      `json:"token_ttl_minutes"`
	}
	if jin(r, &b) != nil {
		jerr(w, http.StatusBadRequest, "bad body")
		return
	}
	if err := validateWrapperStatusURL(b.WrapperStatusURL); err != nil {
		jerr(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.HistoryDays < 1 || b.HistoryDays > 365 {
		jerr(w, http.StatusBadRequest, "history_days must be between 1 and 365")
		return
	}
	if b.MaxSessions < 1 || b.MaxSessions > 10000 {
		jerr(w, http.StatusBadRequest, "max_sessions must be between 1 and 10000")
		return
	}
	if b.TokenTTLMinutes < 1 || b.TokenTTLMinutes > 1440 {
		jerr(w, http.StatusBadRequest, "token_ttl_minutes must be between 1 and 1440")
		return
	}
	for _, cidr := range b.AllowedCIDRs {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			jerr(w, http.StatusBadRequest, "bad CIDR: "+cidr)
			return
		}
	}
	if err := a.cfg.Update(func(c *Config) {
		c.WrapperStatusURL = b.WrapperStatusURL
		c.HistoryDays = b.HistoryDays
		c.AllowedCIDRs = b.AllowedCIDRs
		c.MaxSessions = b.MaxSessions
		c.TokenTTLMinutes = b.TokenTTLMinutes
	}); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if a.history != nil {
		if err := a.history.SetRetention(b.HistoryDays); err != nil {
			jerr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	a.gw.SyncFirewall()
	a.settings(w, r)
}

func (a *API) statusHistory(w http.ResponseWriter, r *http.Request) {
	if a.history == nil {
		jerr(w, http.StatusServiceUnavailable, "status history is unavailable")
		return
	}
	days := a.cfg.Get().HistoryDays
	if value := r.URL.Query().Get("days"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			jerr(w, http.StatusBadRequest, "days must be a positive number")
			return
		}
		if n < days {
			days = n
		}
	}
	samples := a.history.Samples(days)
	total := len(samples)
	jout(w, http.StatusOK, map[string]any{
		"days": days, "total_samples": total,
		"samples": downsampleHistory(samples, maxHistoryChartSamples),
	})
}

type certificateInfo struct {
	Ready       bool     `json:"ready"`
	Source      string   `json:"source"`
	Subject     string   `json:"subject,omitempty"`
	DNSNames    []string `json:"dns_names,omitempty"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	Error       string   `json:"error,omitempty"`
}

func certificateStatus(c Config) certificateInfo {
	if c.CertFile == "" && c.KeyFile == "" {
		return certificateInfo{Ready: true, Source: "auto-generated self-signed certificate"}
	}
	info := certificateInfo{Source: "uploaded certificate"}
	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Subject = leaf.Subject.String()
	info.DNSNames = leaf.DNSNames
	info.ExpiresAt = leaf.NotAfter.Format(time.RFC3339)
	fingerprint := sha256.Sum256(leaf.Raw)
	info.Fingerprint = fmt.Sprintf("%X", fingerprint)
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		info.Error = "certificate is not currently valid"
		return info
	}
	if len(leaf.ExtKeyUsage) > 0 {
		serverAuth := false
		for _, usage := range leaf.ExtKeyUsage {
			if usage == x509.ExtKeyUsageServerAuth || usage == x509.ExtKeyUsageAny {
				serverAuth = true
			}
		}
		if !serverAuth {
			info.Error = "certificate is not valid for server authentication"
			return info
		}
	}
	info.Ready = true
	return info
}

func (a *API) uploadCertificate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		jerr(w, http.StatusBadRequest, "certificate upload must be at most 4 MB")
		return
	}
	certFile, certHeader, err := r.FormFile("certificate")
	if err != nil {
		jerr(w, http.StatusBadRequest, "certificate file is required")
		return
	}
	defer certFile.Close()
	keyFile, keyHeader, err := r.FormFile("private_key")
	if err != nil {
		jerr(w, http.StatusBadRequest, "private key file is required")
		return
	}
	defer keyFile.Close()
	if !validCertificateUpload(certHeader, keyHeader) {
		jerr(w, http.StatusBadRequest, "certificate must be .crt or .pem and private key must be .key or .pem")
		return
	}
	certPEM, err := readUpload(certFile)
	if err != nil {
		jerr(w, http.StatusBadRequest, "could not read certificate: "+err.Error())
		return
	}
	keyPEM, err := readUpload(keyFile)
	if err != nil {
		jerr(w, http.StatusBadRequest, "could not read private key: "+err.Error())
		return
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		jerr(w, http.StatusBadRequest, "certificate and private key do not form a valid pair: "+err.Error())
		return
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		jerr(w, http.StatusBadRequest, "invalid certificate: "+err.Error())
		return
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		jerr(w, http.StatusBadRequest, "certificate is not currently valid")
		return
	}
	info := certificateStatusForPair(pair, leaf)
	if !info.Ready {
		jerr(w, http.StatusBadRequest, info.Error)
		return
	}

	dir := filepath.Join(os.Getenv("ProgramData"), "WebRDPAgent", "tls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		jerr(w, http.StatusInternalServerError, "create certificate directory: "+err.Error())
		return
	}
	id := randToken()[:16]
	certPath := filepath.Join(dir, "upload-"+id+"-cert.pem")
	keyPath := filepath.Join(dir, "upload-"+id+"-key.pem")
	if err := writePrivateFile(certPath, certPEM, 0o600); err != nil {
		jerr(w, http.StatusInternalServerError, "save certificate: "+err.Error())
		return
	}
	if err := writePrivateFile(keyPath, keyPEM, 0o600); err != nil {
		removeUploadedFile(certPath)
		jerr(w, http.StatusInternalServerError, "save private key: "+err.Error())
		return
	}
	old := a.cfg.Get()
	if err := a.cfg.Update(func(c *Config) {
		c.CertFile = certPath
		c.KeyFile = keyPath
	}); err != nil {
		removeUploadedFile(certPath)
		removeUploadedFile(keyPath)
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	removeManagedCertificate(old.CertFile, dir)
	removeManagedCertificate(old.KeyFile, dir)
	jout(w, http.StatusOK, certificateStatus(a.cfg.Get()))
	a.restartGatewayAfterResponse("certificate upload")
}

func validCertificateUpload(cert, key *multipart.FileHeader) bool {
	certExt := strings.ToLower(filepath.Ext(cert.Filename))
	keyExt := strings.ToLower(filepath.Ext(key.Filename))
	return (certExt == ".crt" || certExt == ".pem") && (keyExt == ".key" || keyExt == ".pem")
}

func readUpload(file multipart.File) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, (2<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 2<<20 {
		return nil, fmt.Errorf("file exceeds 2 MB")
	}
	return data, nil
}

func writePrivateFile(path string, data []byte, mode os.FileMode) error {
	return os.WriteFile(path, data, mode)
}

func removeUploadedFile(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		log.Printf("remove uploaded certificate file %q: %v", path, err)
	}
}

func removeManagedCertificate(path, dir string) {
	name := filepath.Base(path)
	if filepath.Dir(filepath.Clean(path)) != filepath.Clean(dir) || !strings.HasPrefix(name, "upload-") {
		return
	}
	suffix := ""
	for _, candidate := range []string{"-cert.pem", "-key.pem"} {
		if strings.HasSuffix(name, candidate) {
			suffix = candidate
			break
		}
	}
	token := strings.TrimSuffix(strings.TrimPrefix(name, "upload-"), suffix)
	if suffix == "" || len(token) != 16 {
		return
	}
	if _, err := hex.DecodeString(token); err != nil {
		return
	}
	removeUploadedFile(path)
}

func certificateStatusForPair(pair tls.Certificate, leaf *x509.Certificate) certificateInfo {
	fingerprint := sha256.Sum256(leaf.Raw)
	info := certificateInfo{
		Ready:       true,
		Source:      "uploaded certificate",
		Subject:     leaf.Subject.String(),
		DNSNames:    leaf.DNSNames,
		ExpiresAt:   leaf.NotAfter.Format(time.RFC3339),
		Fingerprint: fmt.Sprintf("%X", fingerprint),
	}
	if len(pair.Certificate) == 0 {
		info.Ready = false
		info.Error = "certificate chain is empty"
	}
	if len(leaf.ExtKeyUsage) > 0 {
		serverAuth := false
		for _, usage := range leaf.ExtKeyUsage {
			if usage == x509.ExtKeyUsageServerAuth || usage == x509.ExtKeyUsageAny {
				serverAuth = true
			}
		}
		if !serverAuth {
			info.Ready = false
			info.Error = "certificate is not valid for server authentication"
		}
	}
	return info
}

func (a *API) clearCertificate(w http.ResponseWriter, r *http.Request) {
	old := a.cfg.Get()
	if err := a.cfg.Update(func(c *Config) {
		c.CertFile = ""
		c.KeyFile = ""
	}); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	dir := filepath.Join(os.Getenv("ProgramData"), "WebRDPAgent", "tls")
	removeManagedCertificate(old.CertFile, dir)
	removeManagedCertificate(old.KeyFile, dir)
	jout(w, http.StatusOK, certificateStatus(a.cfg.Get()))
	a.restartGatewayAfterResponse("select automatic certificate")
}

// regenerateAutomaticCertificate replaces the managed self-signed pair. It
// never deletes user-uploaded files until the new pair has been created.
func (a *API) regenerateAutomaticCertificate(w http.ResponseWriter, r *http.Request) {
	old := a.cfg.Get()
	cf, kf := automaticCertificatePaths()
	if err := os.Remove(cf); err != nil && !os.IsNotExist(err) {
		jerr(w, http.StatusInternalServerError, "remove existing automatic certificate: "+err.Error())
		return
	}
	if err := os.Remove(kf); err != nil && !os.IsNotExist(err) {
		jerr(w, http.StatusInternalServerError, "remove existing automatic private key: "+err.Error())
		return
	}
	if _, _, err := ensureCert(); err != nil {
		jerr(w, http.StatusInternalServerError, "generate automatic certificate: "+err.Error())
		return
	}
	if err := a.cfg.Update(func(c *Config) {
		c.CertFile = ""
		c.KeyFile = ""
	}); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	dir := filepath.Join(os.Getenv("ProgramData"), "WebRDPAgent", "tls")
	removeManagedCertificate(old.CertFile, dir)
	removeManagedCertificate(old.KeyFile, dir)
	jout(w, http.StatusOK, certificateStatus(a.cfg.Get()))
	a.restartGatewayAfterResponse("generate automatic certificate")
}

// A management request can arrive through the gateway being restarted. Delay
// the restart until its JSON response has left the connection; otherwise the
// HTTP server waits for its own active handler and the browser sees a failure.
func (a *API) restartGatewayAfterResponse(reason string) {
	if !a.gw.Running() {
		return
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		if err := a.gw.Restart(); err != nil {
			log.Printf("restart web gateway after %s: %v", reason, err)
		}
	}()
}

func (a *API) webSet(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := a.cfg.Update(func(c *Config) {
			c.WebEnabled = on
			c.WebEnabledSet = true
		}); err != nil {
			jerr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !on {
			a.gw.mu.Lock()
			for _, s := range a.gw.sess {
				s.closeFn()
			}
			a.gw.mu.Unlock()
		}
		a.status(w, r)
	}
}

func (a *API) webPort(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Port int `json:"port"`
	}
	if jin(r, &b) != nil || b.Port < 1 || b.Port > 65535 {
		jerr(w, 400, "port 1-65535")
		return
	}
	if err := a.cfg.Update(func(c *Config) { c.WebPort = b.Port }); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if a.gw.Running() {
		if err := a.gw.Restart(); err != nil {
			jerr(w, 500, err.Error())
			return
		}
	}
	a.status(w, r)
}

func (a *API) webAllow(w http.ResponseWriter, r *http.Request) {
	var b struct {
		CIDRs []string `json:"cidrs"`
	}
	if jin(r, &b) != nil {
		jerr(w, 400, "bad body")
		return
	}
	for _, c := range b.CIDRs {
		if _, _, err := net.ParseCIDR(c); err != nil {
			jerr(w, 400, "bad CIDR: "+c)
			return
		}
	}
	if err := a.cfg.Update(func(c *Config) { c.AllowedCIDRs = b.CIDRs }); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.gw.SyncFirewall()
	a.status(w, r)
}

func (a *API) webLimits(w http.ResponseWriter, r *http.Request) {
	var b struct {
		MaxSessions     int `json:"max_sessions"`
		TokenTTLMinutes int `json:"token_ttl_minutes"`
	}
	if jin(r, &b) != nil {
		jerr(w, 400, "bad body")
		return
	}
	if err := a.cfg.Update(func(c *Config) {
		if b.MaxSessions > 0 {
			c.MaxSessions = b.MaxSessions
		}
		if b.TokenTTLMinutes > 0 {
			c.TokenTTLMinutes = b.TokenTTLMinutes
		}
	}); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.status(w, r)
}

// Issues a short-lived token the browser client presents as its "auth token".
func (a *API) webToken(w http.ResponseWriter, r *http.Request) {
	c := a.cfg.Get()
	ttl := time.Duration(c.TokenTTLMinutes) * time.Minute
	tok := a.gw.Tokens.New(ttl)
	host, _ := os.Hostname()
	jout(w, 200, map[string]any{
		"token": tok, "expires_in_seconds": int(ttl.Seconds()),
		"web_url":       fmt.Sprintf("https://%s:%d/", host, c.WebPort),
		"proxy_address": fmt.Sprintf("wss://%s:%d/jet/rdp", host, c.WebPort),
	})
}

func (a *API) webSessions(w http.ResponseWriter, r *http.Request) {
	jout(w, 200, a.gw.Sessions())
}

func (a *API) webKill(w http.ResponseWriter, r *http.Request) {
	if !a.gw.Kill(r.PathValue("id")) {
		jerr(w, 404, "no such session")
		return
	}
	jout(w, 200, map[string]string{"ok": "closed"})
}

func (a *API) rdpSet(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := SetRDPEnabled(on); err != nil {
			jerr(w, 500, err.Error())
			return
		}
		a.status(w, r)
	}
}

func (a *API) rdpPort(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Port int `json:"port"`
	}
	if jin(r, &b) != nil || b.Port < 1 || b.Port > 65535 {
		jerr(w, 400, "port 1-65535")
		return
	}
	if err := SetRDPPort(b.Port); err != nil {
		jerr(w, 500, err.Error())
		return
	}
	if err := a.cfg.Update(func(c *Config) { c.RDPTarget = "127.0.0.1:" + strconv.Itoa(b.Port) }); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jout(w, 200, map[string]string{"note": "call POST /rdp/restart-service to apply"})
}

func (a *API) rdpNLA(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Enabled bool `json:"enabled"`
	}
	if jin(r, &b) != nil {
		jerr(w, 400, "bad body")
		return
	}
	if err := SetNLA(b.Enabled); err != nil {
		jerr(w, 500, err.Error())
		return
	}
	a.status(w, r)
}

func (a *API) rdpRestart(w http.ResponseWriter, r *http.Request) {
	out, err := RestartRDPService()
	if err != nil {
		jerr(w, 500, out)
		return
	}
	jout(w, 200, map[string]string{"ok": "restarted"})
}

func (a *API) sessions(w http.ResponseWriter, r *http.Request) {
	out, err := Sessions()
	if err != nil {
		jerr(w, 500, out)
		return
	}
	jout(w, 200, map[string]string{"raw": out})
}

func (a *API) logoff(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		jerr(w, 400, "bad id")
		return
	}
	out, err := LogoffSession(id)
	if err != nil {
		jerr(w, 500, out)
		return
	}
	jout(w, 200, map[string]string{"ok": "logged off"})
}

func (a *API) users(w http.ResponseWriter, r *http.Request) {
	out, err := ListRDPUsers()
	if err != nil {
		jerr(w, 500, out)
		return
	}
	jout(w, 200, map[string]string{"raw": out})
}

func (a *API) userAdd(w http.ResponseWriter, r *http.Request) {
	var b struct {
		User string `json:"user"`
	}
	if jin(r, &b) != nil || b.User == "" {
		jerr(w, 400, "user required")
		return
	}
	out, err := AddRDPUser(b.User)
	if err != nil {
		jerr(w, 500, out)
		return
	}
	jout(w, 200, map[string]string{"ok": "added"})
}

func (a *API) userDel(w http.ResponseWriter, r *http.Request) {
	out, err := DelRDPUser(r.PathValue("name"))
	if err != nil {
		jerr(w, 500, out)
		return
	}
	jout(w, 200, map[string]string{"ok": "removed"})
}

func (a *API) rotate(w http.ResponseWriter, r *http.Request) {
	t := randToken()
	if err := a.cfg.Update(func(c *Config) { c.APIToken = t }); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jout(w, 200, map[string]string{"api_token": t})
}
