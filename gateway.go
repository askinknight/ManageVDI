package main

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

func init() {
	// Windows registry MIME overrides can break module scripts / wasm; pin them.
	mime.AddExtensionType(".js", "text/javascript")
	mime.AddExtensionType(".mjs", "text/javascript")
	mime.AddExtensionType(".css", "text/css")
	mime.AddExtensionType(".wasm", "application/wasm")
}

const fwRule = "WebRDPAgent-Web"

type webSession struct {
	ID      string    `json:"id"`
	Remote  string    `json:"remote"`
	Started time.Time `json:"started"`
	closeFn func()
}

// Gateway = HTTPS site (IronRDP client) + /jet/rdp RDCleanPath WebSocket proxy.
type Gateway struct {
	cfg    *Store
	Tokens *Tokens
	mu     sync.Mutex
	srv    *http.Server
	sess   map[string]*webSession
}

func NewGateway(c *Store) *Gateway {
	return &Gateway{cfg: c, Tokens: NewTokens(), sess: map[string]*webSession{}}
}

func (g *Gateway) Running() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.srv != nil
}

func (g *Gateway) Start() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.srv != nil {
		return nil
	}
	c := g.cfg.Get()
	cf, kf := c.CertFile, c.KeyFile
	if cf == "" || kf == "" {
		var err error
		if cf, kf, err = ensureCert(); err != nil {
			return err
		}
	}
	cert, err := tls.LoadX509KeyPair(cf, kf)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(c.WebBind, strconv.Itoa(c.WebPort)))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/jet/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("POST /jet/login", g.webLogin)
	mux.HandleFunc("/jet/rdp", g.rdcleanpath)
	mux.HandleFunc("GET /manage", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/manage/", http.StatusTemporaryRedirect)
	})
	mux.Handle("/manage/", http.StripPrefix("/manage/", manageHandler()))
	mux.HandleFunc("GET /rdp", g.rdpLoginPage)
	mux.HandleFunc("POST /api/manage-login", g.manageLogin)
	mux.HandleFunc("GET /api/manage-me", g.manageMe)
	mux.HandleFunc("POST /api/manage-logout", g.manageLogout)
	mux.HandleFunc("POST /api/rdp/connect", HandleRDPConnect)
	mux.HandleFunc("GET /api/manage/stats", g.guard(g.manageStats, false, true))
	mux.HandleFunc("GET /api/manage/systems", g.guard(g.manageSystems, false, true))
	mux.HandleFunc("GET /api/manage/rdp-status", g.guard(g.manageRDPStatus, false, true))
	mux.HandleFunc("GET /api/manage/events", g.guard(g.manageEvents, false, true))
	mux.HandleFunc("GET /api/manage/applications", g.guard(g.manageApplications, false, true))
	mux.HandleFunc("POST /api/manage/launch-token", g.guard(g.manageLaunchToken, false, false))
	mux.HandleFunc("GET /api/manage/nodes", g.guard(g.manageNodesGet, false, false))
	mux.HandleFunc("POST /api/manage/nodes", g.guard(g.manageNodesAdd, true, false))
	mux.HandleFunc("DELETE /api/manage/nodes/{id}", g.guard(g.manageNodesDelete, true, false))
	mux.HandleFunc("GET /api/manage/node-stats", g.guard(g.manageNodeStats, false, true))
	mux.HandleFunc("POST /api/manage/sessions/{id}/logoff", g.guard(g.manageSessionLogoff, true, true))
	mux.HandleFunc("POST /api/manage/sessions/{id}/disconnect", g.guard(g.manageSessionDisconnect, true, true))
	mux.HandleFunc("GET /api/manage/config", g.guard(g.manageGetConfig, false, false))
	mux.HandleFunc("PUT /api/manage/config", g.guard(g.manageSaveConfig, true, false))
	mux.HandleFunc("POST /api/manage/pair-token/rotate", g.guard(g.managePairTokenRotate, true, false))
	controlAPI := &API{cfg: g.cfg, gw: g}
	mux.HandleFunc("POST /api/manage/certificate", g.guard(controlAPI.uploadCertificate, true, false))
	mux.HandleFunc("POST /api/manage/certificate/generate", g.guard(controlAPI.regenerateAutomaticCertificate, true, false))
	mux.HandleFunc("POST /api/manage/web/enable", g.guard(g.manageWebSet(true), true, false))
	mux.HandleFunc("POST /api/manage/web/disable", g.guard(g.manageWebSet(false), true, false))
	mux.HandleFunc("POST /api/manage/rdp/enable", g.guard(controlAPI.rdpSet(true), true, false))
	mux.HandleFunc("POST /api/manage/rdp/disable", g.guard(controlAPI.rdpSet(false), true, false))
	mux.HandleFunc("PUT /api/manage/rdp/port", g.guard(controlAPI.rdpPort, true, false))
	mux.HandleFunc("PUT /api/manage/rdp/nla", g.guard(controlAPI.rdpNLA, true, false))
	mux.HandleFunc("POST /api/manage/rdp/restart-service", g.guard(controlAPI.rdpRestart, true, false))
	mux.Handle("/api/v1/", NewAPI(g.cfg, g))

	// Serve IronRDP WASM/JS modules for relative imports ("../iron-remote-desktop/") resolved from /node/{id}/session.html
	mux.Handle("/node/iron-remote-desktop/", http.StripPrefix("/node", uiHandler()))
	mux.Handle("/node/iron-remote-desktop-rdp/", http.StripPrefix("/node", uiHandler()))
	mux.HandleFunc("/node/{id}/{rest...}", g.proxyNodeWeb)

	mux.Handle("/", uiHandler())
	// HTTP/1.1 only (no h2): WebSocket upgrade needs it.
	tc := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv := &http.Server{Handler: g.allow(mux), ReadHeaderTimeout: 10 * time.Second}
	g.srv = srv
	g.syncFirewallLocked(c)
	go srv.Serve(tls.NewListener(ln, tc))
	return nil
}

func (g *Gateway) webLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "https" || u.Host != r.Host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Username == "" || request.Password == "" {
		http.Error(w, "username and password are required", http.StatusBadRequest)
		return
	}
	if !g.cfg.Get().WebEnabled {
		http.Error(w, "Web RDP is disabled by the administrator", http.StatusServiceUnavailable)
		return
	}
	if len(request.Username) > 256 || len(request.Password) > 1024 || validateWindowsCredentials(request.Username, request.Password) != nil {
		http.Error(w, "invalid Windows credentials", http.StatusUnauthorized)
		return
	}

	ttl := time.Duration(g.cfg.Get().TokenTTLMinutes) * time.Minute
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"token": g.Tokens.New(ttl), "expires_in_seconds": int(ttl.Seconds()),
	}); err != nil {
		log.Printf("web login response: %v", err)
	}
}

func (g *Gateway) Stop() {
	g.mu.Lock()
	srv := g.srv
	g.srv = nil
	for _, s := range g.sess {
		s.closeFn()
	}
	g.mu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	srv.Close()
	run("netsh", "advfirewall", "firewall", "delete", "rule", "name="+fwRule)
}

func (g *Gateway) Restart() error { g.Stop(); return g.Start() }

func (g *Gateway) SyncFirewall() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.srv != nil {
		g.syncFirewallLocked(g.cfg.Get())
	}
}

func (g *Gateway) syncFirewallLocked(c Config) {
	run("netsh", "advfirewall", "firewall", "delete", "rule", "name="+fwRule)
	remote := "any"
	if len(c.AllowedCIDRs) > 0 {
		remote = strings.Join(c.AllowedCIDRs, ",")
	}
	run("netsh", "advfirewall", "firewall", "add", "rule", "name="+fwRule, "dir=in", "action=allow",
		"protocol=TCP", fmt.Sprintf("localport=%d", c.WebPort), "remoteip="+remote)
}

func (g *Gateway) allow(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cidrs := g.cfg.Get().AllowedCIDRs; len(cidrs) > 0 {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			ip := net.ParseIP(host)
			ok := false
			for _, c := range cidrs {
				if _, n, err := net.ParseCIDR(c); err == nil && ip != nil && n.Contains(ip) {
					ok = true
					break
				}
			}
			if !ok {
				log.Printf("web gateway denied %s from %s by IP allowlist", r.URL.Path, r.RemoteAddr)
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ---- web sessions ----

func (g *Gateway) addSession(remote string, closeFn func()) (*webSession, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.sess) >= g.cfg.Get().MaxSessions {
		return nil, false
	}
	s := &webSession{ID: randToken()[:12], Remote: remote, Started: time.Now(), closeFn: closeFn}
	g.sess[s.ID] = s
	return s, true
}

func (g *Gateway) delSession(id string) {
	g.mu.Lock()
	delete(g.sess, id)
	g.mu.Unlock()
}

func (g *Gateway) Sessions() []webSession {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]webSession, 0, len(g.sess))
	for _, s := range g.sess {
		out = append(out, *s)
	}
	return out
}

func (g *Gateway) Kill(id string) bool {
	g.mu.Lock()
	s := g.sess[id]
	g.mu.Unlock()
	if s == nil {
		return false
	}
	s.closeFn()
	return true
}

// ---- Manage login (AD + local Administrators group) ----

func localIPv4s() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var ips []string
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			ips = append(ips, ipn.IP.String())
		}
	}
	return ips
}

func getLocalIPv4() string {
	if ips := localIPv4s(); len(ips) > 0 {
		return ips[0]
	}
	return "127.0.0.1"
}

func bindOptions() []string {
	return append([]string{"0.0.0.0", "127.0.0.1"}, localIPv4s()...)
}

func validBind(addr string) bool {
	for _, option := range bindOptions() {
		if option == addr {
			return true
		}
	}
	return false
}

type SessionItem struct {
	SessionName string `json:"session_name"`
	Username    string `json:"username"`
	ID          int    `json:"id"`
	State       string `json:"state"`
}

func parseSessionList(raw string) []SessionItem {
	var list []SessionItem
	lines := strings.Split(raw, "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "SESSIONNAME") || strings.HasPrefix(l, "---") {
			continue
		}
		fields := strings.Fields(l)
		if len(fields) >= 3 {
			item := SessionItem{}
			item.SessionName = fields[0]
			if len(fields) >= 4 {
				item.Username = fields[1]
				item.ID, _ = strconv.Atoi(fields[2])
				item.State = fields[3]
			} else {
				item.ID, _ = strconv.Atoi(fields[1])
				item.State = fields[2]
			}
			list = append(list, item)
		}
	}
	return list
}

// ---- Direct RDP Login Page (/rdp) ----

func (g *Gateway) rdpLoginPage(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	ip := getLocalIPv4()
	port := g.cfg.Get().WebPort

	html := `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Sign in | INET VDI Remote Access</title>
    <script src="https://cdn.tailwindcss.com"></script>
    <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/@fontsource/metropolis@4.5.12/index.min.css">
    <script src="https://unpkg.com/lucide@latest"></script>
    <style>
        body { font-family: 'Metropolis', -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; background-color: #f5f7fa; color: #313131; }
        .rdp-card { background: #ffffff; border: 1px solid #d7d7d7; border-radius: 4px; padding: 36px 44px; width: 100%; max-width: 440px; box-shadow: 0 10px 25px -5px rgba(0, 0, 0, 0.1), 0 8px 10px -6px rgba(0, 0, 0, 0.1); }
        .hz-input { width: 100%; padding: 7px 11px; border: 1px solid #cccccc; border-radius: 3px; font-size: 13px; outline: none; transition: border-color 0.15s; }
        .hz-input:focus { border-color: #0072a3; box-shadow: 0 0 0 1px #0072a3; }
        .hz-btn-primary { background-color: #0072a3; color: #ffffff; font-weight: 500; border-radius: 3px; padding: 8px 16px; font-size: 13px; width: 100%; display: flex; align-items: center; justify-content: center; gap: 6px; transition: background-color 0.15s; }
        .hz-btn-primary:hover:not(:disabled) { background-color: #005a82; }
        .hz-btn-primary:disabled { opacity: 0.6; cursor: not-allowed; }
        .hz-btn-outline { background-color: #ffffff; color: #333333; border: 1px solid #cccccc; font-weight: 500; border-radius: 3px; padding: 7px 16px; font-size: 12.5px; width: 100%; display: flex; align-items: center; justify-content: center; gap: 6px; transition: all 0.15s; }
        .hz-btn-outline:hover:not(:disabled) { background-color: #f5f5f5; border-color: #b3b3b3; }
    </style>
</head>
<body class="flex flex-col min-h-screen justify-between">
    <!-- Header -->
    <header class="bg-white border-b border-gray-200 px-6 py-3 flex items-center justify-between">
        <div class="flex items-center space-x-2">
            <div class="w-7 h-6 bg-[#3d464d] rounded-[2px] flex items-center justify-center text-white font-bold text-[11px] tracking-tighter">VM</div>
            <span class="text-[15px] font-semibold text-[#313131] tracking-tight">VMware Horizon<sup class="text-[9px] ml-0.5">®</sup> <span class="text-xs font-normal text-gray-500">| Direct RDP Access</span></span>
        </div>
        <div class="text-xs text-gray-500 flex items-center space-x-2">
            <span class="w-2 h-2 rounded-full bg-emerald-500"></span>
            <span>` + host + ` (` + ip + `)</span>
        </div>
    </header>

    <!-- Main Content -->
    <main class="flex-1 flex items-center justify-center p-4">
        <div class="rdp-card space-y-4">
            <div class="text-center space-y-1 pb-2">
                <h1 class="text-xl font-medium text-gray-900">Sign in to Remote Desktop</h1>
                <p class="text-xs text-gray-500">Enter your Active Directory or Windows account credentials</p>
            </div>

            <div class="space-y-3 pt-2">
                <div>
                    <label class="block text-xs font-semibold text-gray-700 mb-1">Username</label>
                    <input type="text" id="rdp-user" placeholder="DOMAIN\username or username" autofocus class="hz-input" />
                </div>
                <div>
                    <label class="block text-xs font-semibold text-gray-700 mb-1">Password</label>
                    <input type="password" id="rdp-pass" placeholder="Password" class="hz-input" />
                </div>
            </div>

            <div id="rdp-error" class="hidden text-xs text-red-600 bg-red-50 border border-red-200 rounded p-2"></div>

            <div class="space-y-2 pt-2">
                <button id="btn-web-connect" onclick="connectWebRdp()" class="hz-btn-primary">
                    <i data-lucide="monitor" class="w-4 h-4"></i>
                    <span>Connect in Browser (Web RDP)</span>
                </button>
                <button id="btn-rdp-download" onclick="downloadRdpFile()" class="hz-btn-outline">
                    <i data-lucide="download" class="w-4 h-4"></i>
                    <span>Download RDP Connection (.rdp)</span>
                </button>
            </div>

            <div class="pt-3 border-t border-gray-100 flex items-center justify-between text-[11px] text-gray-500">
                <span>Direct RDP Port: 3389</span>
                <a href="/manage/" class="text-[#0072a3] hover:underline flex items-center gap-1">
                    <span>Manage Console</span>
                    <i data-lucide="external-link" class="w-3 h-3"></i>
                </a>
            </div>
        </div>
    </main>

    <!-- Footer -->
    <footer class="text-center py-3 text-xs text-gray-400 bg-white border-t border-gray-200">
        VMware Horizon® / INET VDI Web Gateway · Port ` + strconv.Itoa(port) + `
    </footer>

    <script>
        lucide.createIcons();

        function showError(msg) {
            const errEl = document.getElementById('rdp-error');
            errEl.innerText = msg;
            errEl.classList.remove('hidden');
        }

        function clearError() {
            const errEl = document.getElementById('rdp-error');
            errEl.classList.add('hidden');
            errEl.innerText = '';
        }

        async function connectWebRdp() {
            clearError();
            const user = document.getElementById('rdp-user').value.trim();
            const pass = document.getElementById('rdp-pass').value;
            const btn = document.getElementById('btn-web-connect');

            if (!user || !pass) {
                showError('Please enter both username and password.');
                return;
            }

            btn.disabled = true;
            btn.innerHTML = '<span class="animate-spin inline-block w-3.5 h-3.5 border-2 border-white border-t-transparent rounded-full mr-2"></span>Connecting...';

            try {
                const resp = await fetch('/jet/login', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ username: user, password: pass })
                });

                if (!resp.ok) {
                    throw new Error('Invalid Windows or Active Directory credentials');
                }

                const data = await resp.json();
                if (!data.token) {
                    throw new Error('Server did not return a valid connection token');
                }

                // Store credentials for session.html
                sessionStorage.setItem('webrdp_auth', JSON.stringify({
                    username: user,
                    password: pass,
                    token: data.token
                }));

                // Open session view directly
                window.location.href = '/session.html';
            } catch (err) {
                showError(err.message || 'Connection failed');
                btn.disabled = false;
                btn.innerHTML = '<i data-lucide="monitor" class="w-4 h-4"></i><span>Connect in Browser (Web RDP)</span>';
                lucide.createIcons();
            }
        }

        function downloadRdpFile() {
            clearError();
            const user = document.getElementById('rdp-user').value.trim();
            fetch('/api/rdp/connect', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    host: location.hostname,
                    port: 3389,
                    username: user
                })
            }).then(resp => {
                if (!resp.ok) throw new Error('Failed to generate RDP file');
                return resp.blob();
            }).then(blob => {
                const url = URL.createObjectURL(blob);
                const a = document.createElement('a');
                a.href = url;
                a.download = (user ? user.replace(/[^a-zA-Z0-9_-]/g, '_') : 'desktop') + '.rdp';
                a.click();
                URL.revokeObjectURL(url);
            }).catch(err => {
                showError(err.message || 'Failed to download .rdp file');
            });
        }

        document.getElementById('rdp-pass').addEventListener('keypress', (e) => {
            if (e.key === 'Enter') connectWebRdp();
        });
        document.getElementById('rdp-user').addEventListener('keypress', (e) => {
            if (e.key === 'Enter') document.getElementById('rdp-pass').focus();
        });
    </script>
</body>
</html>`

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(html))
}

// ---- Manage login (AD + local Administrators group) ----

func (g *Gateway) manageLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Username == "" || req.Password == "" {
		jout(w, 400, map[string]any{"ok": false, "error": "username and password are required"})
		return
	}
	user, err := authenticateAD(req.Username, req.Password)
	if err != nil {
		jout(w, 401, map[string]any{"ok": false, "error": "Invalid username or password"})
		return
	}
	token := randToken()
	setManageToken(token, user)
	jout(w, 200, map[string]any{
		"ok":       true,
		"token":    token,
		"isAdmin":  user.IsAdmin,
		"role":     userRole(user),
		"isDomain": user.Domain != "." && user.Domain != "",
		"username": user.Username,
		"domain":   user.Domain,
	})
}

func userRole(u *SessionUser) string {
	if u.IsAdmin {
		return "admin"
	}
	return "viewer"
}

func bearerToken(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// guard requires a manage session; adminOnly restricts to Administrators, allowPairToken also accepts this node's pair token.
func (g *Gateway) guard(next http.HandlerFunc, adminOnly, allowPairToken bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token := bearerToken(r)
		if u := manageToken(token); u != nil {
			if adminOnly && !u.IsAdmin {
				jout(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden: administrators only"})
				return
			}
			next(w, r)
			return
		}
		if allowPairToken && token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(g.cfg.Get().PairToken)) == 1 {
			next(w, r)
			return
		}
		jout(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
	}
}

func (g *Gateway) manageMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u := manageToken(bearerToken(r))
	if u == nil {
		jout(w, 401, map[string]any{"authenticated": false})
		return
	}
	jout(w, 200, map[string]any{
		"authenticated": true,
		"isAdmin":       u.IsAdmin,
		"role":          userRole(u),
		"username":      u.Username,
		"domain":        u.Domain,
	})
}

func (g *Gateway) manageLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	deleteManageToken(token)
	jout(w, 200, map[string]any{"ok": true})
}

// ---- Manage direct RDP launch token for the authenticated user ----

func (g *Gateway) manageLaunchToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	u := manageToken(token)
	if u == nil {
		jout(w, 401, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	ttl := time.Duration(g.cfg.Get().TokenTTLMinutes) * time.Minute
	tok := g.Tokens.New(ttl)
	host, _ := os.Hostname()
	ip := getLocalIPv4()

	targetHost := ip
	targetHostname := host
	targetPort := 3389 // default RDP port for a remote (proxied) node
	webHostPort := ""

	if targetNodeID := r.URL.Query().Get("node"); targetNodeID != "" && targetNodeID != "local" {
		c := g.cfg.Get()
		for i := range c.Nodes {
			if c.Nodes[i].ID == targetNodeID || c.Nodes[i].HostPort == targetNodeID {
				hp := c.Nodes[i].HostPort
				webHostPort = hp
				h, _, err := net.SplitHostPort(hp)
				if err == nil {
					targetHost = h
				} else {
					targetHost = hp
				}
				targetHostname = c.Nodes[i].Name
				// NodeConfig เก็บเฉพาะ HostPort (เว็บพอร์ตของโหนดระยะไกล) ไม่มี RDP port
				// ของโหนดปลายทาง จึงใช้พอร์ต RPD มาตรฐานไว้ก่อน
				break
			}
		}
	} else {
		// เครื่องหลัก: bridge ไปยัง RDP ของเครื่องนี้ตามที่กำหนดไว้
		targetPort = RDPPort()
	}

	jout(w, 200, map[string]any{
		"ok":            true,
		"token":         tok,
		"username":      u.Username,
		"domain":        u.Domain,
		"password":      u.Password,
		"host":          targetHost,
		"hostname":      targetHostname,
		"port":          targetPort,
		"web_host_port": webHostPort,
		"expires_in":    int(ttl.Seconds()),
	})
}

// ---- Manage system data (real values from this machine) ----

func (g *Gateway) manageStats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s := GetSystemStats()
	ip := getLocalIPv4()
	host, _ := os.Hostname()
	c := g.cfg.Get()

	// Use WTS-based session list from GetSystemStats (already called above)
	parsedList := s.SessionsList

	freeGB := uint64(0)
	if s.DiskTotalGB > s.DiskUsedGB {
		freeGB = s.DiskTotalGB - s.DiskUsedGB
	}

	jout(w, 200, map[string]any{
		"hostname":              host,
		"ip_address":            ip,
		"os_version":            s.OSVersion,
		"cpu_percent":           s.CPUPercent,
		"memory_total_mb":       s.MemoryTotalMB,
		"memory_used_mb":        s.MemoryUsedMB,
		"memory_percent":        s.MemoryPercent,
		"disk_total_gb":         s.DiskTotalGB,
		"disk_used_gb":          s.DiskUsedGB,
		"disk_free_gb":          freeGB,
		"disk_percent":          s.DiskPercent,
		"uptime":                s.Uptime,
		"uptime_seconds":        s.UptimeSeconds,
		"rdp_port":              s.RDPPort,
		"rdp_enabled":           s.RDPEnabled,
		"nla_enabled":           s.NLAEnabled,
		"total_sessions":        s.TotalSessions,
		"active_sessions":       s.ActiveSessions,
		"idle_sessions":         s.Idle,
		"disconnected_sessions": s.Disconnected,
		"sessions_list":         parsedList,
		"web_port":              c.WebPort,
		"cert_status":           certificateStatus(c),
		"updated_at":            time.Now().Format("01/02/2006, 3:04 PM"),
	})
}

func (g *Gateway) manageSystems(w http.ResponseWriter, r *http.Request) {
	g.manageStats(w, r)
}

func (g *Gateway) manageRDPStatus(w http.ResponseWriter, r *http.Request) {
	jout(w, 200, map[string]any{
		"enabled": RDPEnabled(),
		"port":    RDPPort(),
		"nla":     NLAEnabled(),
		"target":  g.cfg.Get().RDPTarget,
	})
}

func (g *Gateway) manageEvents(w http.ResponseWriter, r *http.Request) {
	if g.proxyNodeManagementRequest(w, r, "/api/manage/events") {
		return
	}
	events, err := RecentWindowsEvents(manageListLimit(r, 100, 500))
	if err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jout(w, http.StatusOK, map[string]any{"events": events})
}

func (g *Gateway) manageApplications(w http.ResponseWriter, r *http.Request) {
	if g.proxyNodeManagementRequest(w, r, "/api/manage/applications") {
		return
	}
	apps, err := InstalledApplications()
	if err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jout(w, http.StatusOK, map[string]any{"applications": apps})
}

func manageListLimit(r *http.Request, fallback, maximum int) int {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 {
		return fallback
	}
	if limit > maximum {
		return maximum
	}
	return limit
}

// proxyNodeManagementRequest forwards read-only inventory data to an added
// node. The remote node receives its pair token and evaluates the request on
// its own Windows installation.
func (g *Gateway) proxyNodeManagementRequest(w http.ResponseWriter, r *http.Request, path string) bool {
	nodeID := r.URL.Query().Get("node")
	if nodeID == "" || nodeID == "local" {
		return false
	}
	c := g.cfg.Get()
	var node *NodeConfig
	for i := range c.Nodes {
		if c.Nodes[i].ID == nodeID || c.Nodes[i].HostPort == nodeID {
			node = &c.Nodes[i]
			break
		}
	}
	if node == nil {
		jerr(w, http.StatusNotFound, "remote node not found")
		return true
	}
	query := r.URL.Query()
	query.Del("node")
	remoteURL := (&url.URL{Scheme: "https", Host: node.HostPort, Path: path, RawQuery: query.Encode()}).String()
	req, err := http.NewRequest(http.MethodGet, remoteURL, nil)
	if err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return true
	}
	req.Header.Set("Authorization", "Bearer "+node.Token)
	resp, err := remoteNodeClient.Do(req)
	if err != nil {
		jerr(w, http.StatusBadGateway, "failed to contact remote node: "+err.Error())
		return true
	}
	defer resp.Body.Close()
	var body any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		jerr(w, http.StatusBadGateway, "invalid response from remote node: "+err.Error())
		return true
	}
	jout(w, resp.StatusCode, body)
	return true
}

// proxyNodeWeb proxies web assets, /jet/login, and /jet/rdp WebSocket connections
// to a paired remote node so private nodes are reachable via the public gateway.
func (g *Gateway) proxyNodeWeb(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	c := g.cfg.Get()
	var targetNode *NodeConfig
	for i := range c.Nodes {
		if c.Nodes[i].ID == nodeID || c.Nodes[i].HostPort == nodeID {
			targetNode = &c.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		http.Error(w, "remote node not found", http.StatusNotFound)
		return
	}

	prefix := "/node/" + nodeID
	trimmed := strings.TrimPrefix(r.URL.Path, prefix)
	if trimmed == "/manage" {
		http.Redirect(w, r, prefix+"/manage/", http.StatusTemporaryRedirect)
		return
	}

	targetURL := &url.URL{
		Scheme: "https",
		Host:   targetNode.HostPort,
	}

	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = targetURL.Scheme
			req.URL.Host = targetURL.Host
			p := strings.TrimPrefix(req.URL.Path, prefix)
			if p == "" {
				p = "/"
			}
			req.URL.Path = p
			if req.URL.RawPath != "" {
				req.URL.RawPath = strings.TrimPrefix(req.URL.RawPath, prefix)
			}
			req.Host = targetURL.Host
			if req.Header.Get("Origin") != "" {
				req.Header.Set("Origin", "https://"+targetURL.Host)
			}
		},
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
			ForceAttemptHTTP2: false,
		},
	}

	log.Printf("proxyNodeWeb: %s %s -> https://%s%s", r.Method, r.URL.Path, targetURL.Host, trimmed)
	proxy.ServeHTTP(w, r)
}

// manageWebSet enables or disables browser-based RDP while keeping the
// management console available, so an administrator can safely turn it back
// on without needing a local shell.
func (g *Gateway) manageWebSet(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := g.cfg.Update(func(c *Config) {
			c.WebEnabled = on
			c.WebEnabledSet = true
		}); err != nil {
			jerr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !on {
			g.mu.Lock()
			for _, s := range g.sess {
				s.closeFn()
			}
			g.mu.Unlock()
		}
		jout(w, http.StatusOK, map[string]any{"ok": true, "web_enabled": on})
	}
}

// ---- Multi-Node Management ----

func (g *Gateway) manageNodesGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c := g.cfg.Get()
	host, _ := os.Hostname()
	ip := getLocalIPv4()
	jout(w, 200, map[string]any{
		"local": map[string]any{
			"id":        "local",
			"name":      host + " (Local)",
			"host_port": net.JoinHostPort("127.0.0.1", strconv.Itoa(c.WebPort)),
			"is_local":  true,
			"hostname":  host,
			"ip":        ip,
			"port":      c.WebPort,
			"status":    "Online",
		},
		"nodes": nodeViews(c.Nodes),
	})
}

type nodeView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	HostPort string `json:"host_port"`
}

func nodeViews(nodes []NodeConfig) []nodeView {
	views := make([]nodeView, 0, len(nodes))
	for _, n := range nodes {
		views = append(views, nodeView{ID: n.ID, Name: n.Name, HostPort: n.HostPort})
	}
	return views
}

func (g *Gateway) manageNodesAdd(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Name     string `json:"name"`
		HostPort string `json:"host_port"`
		Token    string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.HostPort == "" {
		jout(w, 400, map[string]any{"ok": false, "error": "host_port is required (e.g. 192.168.1.50:8443)"})
		return
	}
	req.HostPort = strings.TrimSpace(req.HostPort)
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" {
		jout(w, 400, map[string]any{"ok": false, "error": "pairing token of the remote node is required"})
		return
	}
	if !strings.Contains(req.HostPort, ":") {
		req.HostPort += ":8443"
	}
	if req.Name == "" {
		req.Name = req.HostPort
	}
	newNode := NodeConfig{
		ID:       "node-" + randToken()[:8],
		Name:     req.Name,
		HostPort: req.HostPort,
		Token:    req.Token,
	}
	if err := g.cfg.Update(func(c *Config) {
		c.Nodes = append(c.Nodes, newNode)
	}); err != nil {
		jout(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jout(w, 200, map[string]any{"ok": true, "node": nodeViews([]NodeConfig{newNode})[0], "nodes": nodeViews(g.cfg.Get().Nodes)})
}

func (g *Gateway) manageNodesDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	if id == "" {
		id = r.URL.Query().Get("id")
	}
	if id == "" || id == "local" {
		jout(w, 400, map[string]any{"ok": false, "error": "cannot delete local node"})
		return
	}
	if err := g.cfg.Update(func(c *Config) {
		var filtered []NodeConfig
		for _, n := range c.Nodes {
			if n.ID != id {
				filtered = append(filtered, n)
			}
		}
		c.Nodes = filtered
	}); err != nil {
		jout(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jout(w, 200, map[string]any{"ok": true, "nodes": nodeViews(g.cfg.Get().Nodes)})
}

var remoteNodeClient = &http.Client{
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	},
	Timeout: 6 * time.Second,
}

func (g *Gateway) manageNodeStats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		jerr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	raw := r.URL.Query().Get("node")
	if raw == "" || raw == "local" {
		g.manageStats(w, r)
		return
	}

	c := g.cfg.Get()
	var targetNode *NodeConfig
	for i := range c.Nodes {
		if c.Nodes[i].ID == raw || c.Nodes[i].HostPort == raw {
			targetNode = &c.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		jout(w, 404, map[string]any{"error": "node not found", "offline": true})
		return
	}
	auth := ""
	if strings.TrimSpace(targetNode.Token) != "" {
		auth = "Bearer " + targetNode.Token
	}
	remoteURL := (&url.URL{
		Scheme: "https",
		Host:   targetNode.HostPort,
		Path:   "/api/manage/stats",
	}).String()
	remoteReq, err := http.NewRequest(http.MethodGet, remoteURL, nil)
	if err != nil {
		jout(w, 502, map[string]any{"error": "invalid remote node address: " + err.Error(), "offline": true, "hostname": targetNode.Name})
		return
	}
	if auth != "" {
		remoteReq.Header.Set("Authorization", auth)
	}
	resp, err := remoteNodeClient.Do(remoteReq)
	if err != nil {
		jout(w, 502, map[string]any{
			"error":    "failed to connect to remote node: " + err.Error(),
			"offline":  true,
			"hostname": targetNode.Name,
			"node_id":  targetNode.ID,
		})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		jout(w, 502, map[string]any{
			"error":    fmt.Sprintf("remote node rejected stats request (HTTP %d); check its pairing token", resp.StatusCode),
			"offline":  true,
			"hostname": targetNode.Name,
			"node_id":  targetNode.ID,
		})
		return
	}
	var remoteData map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&remoteData); err != nil {
		jout(w, 502, map[string]any{"error": "invalid response from remote node: " + err.Error(), "offline": true})
		return
	}
	remoteData["node_id"] = targetNode.ID
	remoteData["node_name"] = targetNode.Name
	remoteData["is_remote"] = true
	jout(w, 200, remoteData)
}

// manageSessionLogoff handles logging off a session on local or remote machine.
func (g *Gateway) manageSessionLogoff(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		jerr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		jerr(w, http.StatusBadRequest, "invalid session id")
		return
	}

	targetNodeID := r.URL.Query().Get("node")
	if targetNodeID == "" || targetNodeID == "local" {
		if err := LogoffUserSession(id); err != nil {
			jerr(w, http.StatusInternalServerError, "failed to log off session: "+err.Error())
			return
		}
		jout(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("Session %d logged off successfully", id)})
		return
	}

	c := g.cfg.Get()
	var targetNode *NodeConfig
	for i := range c.Nodes {
		if c.Nodes[i].ID == targetNodeID || c.Nodes[i].HostPort == targetNodeID {
			targetNode = &c.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		jerr(w, http.StatusNotFound, "remote node not found")
		return
	}

	remoteURL := (&url.URL{
		Scheme: "https",
		Host:   targetNode.HostPort,
		Path:   fmt.Sprintf("/api/manage/sessions/%d/logoff", id),
	}).String()

	req, err := http.NewRequest(http.MethodPost, remoteURL, nil)
	if err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.TrimSpace(targetNode.Token) != "" {
		req.Header.Set("Authorization", "Bearer "+targetNode.Token)
	}

	resp, err := remoteNodeClient.Do(req)
	if err != nil {
		jerr(w, http.StatusBadGateway, "failed to contact remote node: "+err.Error())
		return
	}
	defer resp.Body.Close()

	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	jout(w, resp.StatusCode, body)
}

// manageSessionDisconnect handles disconnecting a session on local or remote machine.
func (g *Gateway) manageSessionDisconnect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		jerr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		jerr(w, http.StatusBadRequest, "invalid session id")
		return
	}

	targetNodeID := r.URL.Query().Get("node")
	if targetNodeID == "" || targetNodeID == "local" {
		if err := DisconnectUserSession(id); err != nil {
			jerr(w, http.StatusInternalServerError, "failed to disconnect session: "+err.Error())
			return
		}
		jout(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("Session %d disconnected successfully", id)})
		return
	}

	c := g.cfg.Get()
	var targetNode *NodeConfig
	for i := range c.Nodes {
		if c.Nodes[i].ID == targetNodeID || c.Nodes[i].HostPort == targetNodeID {
			targetNode = &c.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		jerr(w, http.StatusNotFound, "remote node not found")
		return
	}

	remoteURL := (&url.URL{
		Scheme: "https",
		Host:   targetNode.HostPort,
		Path:   fmt.Sprintf("/api/manage/sessions/%d/disconnect", id),
	}).String()

	req, err := http.NewRequest(http.MethodPost, remoteURL, nil)
	if err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.TrimSpace(targetNode.Token) != "" {
		req.Header.Set("Authorization", "Bearer "+targetNode.Token)
	}

	resp, err := remoteNodeClient.Do(req)
	if err != nil {
		jerr(w, http.StatusBadGateway, "failed to contact remote node: "+err.Error())
		return
	}
	defer resp.Body.Close()

	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	jout(w, resp.StatusCode, body)
}

func (g *Gateway) manageGetConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c := g.cfg.Get()
	view := map[string]any{
		"web_bind":          c.WebBind,
		"web_port":          c.WebPort,
		"allowed_cidrs":     c.AllowedCIDRs,
		"max_sessions":      c.MaxSessions,
		"token_ttl_minutes": c.TokenTTLMinutes,
		"web_enabled":       c.WebEnabled,
		"nodes":             nodeViews(c.Nodes),
		"running":           g.Running(),
	}
	u := manageToken(bearerToken(r))
	if u != nil && u.IsAdmin {
		view["pair_token"] = c.PairToken
	}
	jout(w, http.StatusOK, view)
}

func (g *Gateway) manageSaveConfig(w http.ResponseWriter, r *http.Request) {
	// Admin only: binding to a different interface or changing ports restarts
	// the HTTPS listener, so the caller must be a full Administrator.
	if _, ok := requireAdmin(bearerToken(r)); !ok {
		jerr(w, http.StatusForbidden, "admin access required")
		return
	}
	var b struct {
		WebBind         string   `json:"web_bind"`
		WebPort         int      `json:"web_port"`
		AllowedCIDRs    []string `json:"allowed_cidrs"`
		MaxSessions     int      `json:"max_sessions"`
		TokenTTLMinutes int      `json:"token_ttl_minutes"`
	}
	if jin(r, &b) != nil {
		jerr(w, http.StatusBadRequest, "bad body")
		return
	}
	if b.WebPort < 1 || b.WebPort > 65535 {
		jerr(w, http.StatusBadRequest, "web_port must be between 1 and 65535")
		return
	}
	if !validBind(b.WebBind) {
		jerr(w, http.StatusBadRequest, "web_bind must be 0.0.0.0, 127.0.0.1, or an IPv4 address of this machine")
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

	old := g.cfg.Get()
	rebind := old.WebBind != b.WebBind || old.WebPort != b.WebPort
	if rebind && g.Running() {
		ln, err := net.Listen("tcp", net.JoinHostPort(b.WebBind, strconv.Itoa(b.WebPort)))
		if err != nil {
			jerr(w, http.StatusConflict, "cannot listen on "+net.JoinHostPort(b.WebBind, strconv.Itoa(b.WebPort))+": "+err.Error())
			return
		}
		ln.Close()
	}
	if err := g.cfg.Update(func(c *Config) {
		c.WebBind = b.WebBind
		c.WebPort = b.WebPort
		c.AllowedCIDRs = b.AllowedCIDRs
		c.MaxSessions = b.MaxSessions
		c.TokenTTLMinutes = b.TokenTTLMinutes
	}); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	g.SyncFirewall()
	if rebind && g.Running() {
		go func() {
			time.Sleep(500 * time.Millisecond)
			if err := g.Restart(); err != nil {
				log.Printf("restart web gateway after config save: %v", err)
			}
		}()
	}
	g.manageGetConfig(w, r)
}

func (g *Gateway) managePairTokenRotate(w http.ResponseWriter, r *http.Request) {
	t := randToken()
	if err := g.cfg.Update(func(c *Config) { c.PairToken = t }); err != nil {
		jerr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jout(w, http.StatusOK, map[string]any{"pair_token": t})
}
