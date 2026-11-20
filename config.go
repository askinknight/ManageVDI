package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
)

type NodeConfig struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	HostPort string `json:"host_port"`
	Token    string `json:"token"`
}

type Config struct {
	APIAddr          string       `json:"api_addr"`          // control API (keep on loopback)
	APIToken         string       `json:"api_token"`         // Bearer token for the control API
	PairToken        string       `json:"pair_token"`        // read-only token other nodes use to fetch this machine's stats
	WebEnabled       bool         `json:"web_enabled"`       // browser RDP access on/off; management stays available
	WebEnabledSet    bool         `json:"web_enabled_set"`   // distinguishes a new setting from pre-toggle installations
	WebBind          string       `json:"web_bind"`          // e.g. 0.0.0.0
	WebPort          int          `json:"web_port"`          // HTTPS port of the web RDP site
	AllowedCIDRs     []string     `json:"allowed_cidrs"`     // source allowlist for web port; empty = any
	RDPTarget        string       `json:"rdp_target"`        // the RDP server we bridge to (this machine)
	CertFile         string       `json:"cert_file"`         // optional TLS cert; empty = auto self-signed
	KeyFile          string       `json:"key_file"`          // optional TLS key
	MaxSessions      int          `json:"max_sessions"`      // concurrent web RDP sessions
	TokenTTLMinutes  int          `json:"token_ttl_minutes"` // lifetime of a connect token
	WrapperStatusURL string       `json:"wrapper_status_url"`
	HistoryDays      int          `json:"history_days"`
	Nodes            []NodeConfig `json:"nodes,omitempty"`
}

type Store struct {
	mu   sync.RWMutex
	path string
	c    Config
}

func configPath() string {
	d := filepath.Join(os.Getenv("ProgramData"), "WebRDPAgent")
	os.MkdirAll(d, 0o755)
	return filepath.Join(d, "config.json")
}

func randToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func LoadConfig() (*Store, error) {
	s := &Store{path: configPath()}
	if b, err := os.ReadFile(s.path); err == nil {
		if err := json.Unmarshal(b, &s.c); err != nil {
			return nil, err
		}
	}
	d := &s.c
	if d.APIAddr == "" {
		d.APIAddr = "127.0.0.1:9443"
	}
	// Older installations always started the gateway and did not honour
	// WebEnabled. Preserve that behaviour once when upgrading, then let the
	// setting control access to Web RDP from this point onward.
	if !d.WebEnabledSet {
		d.WebEnabled = true
		d.WebEnabledSet = true
	}
	if d.APIToken == "" {
		d.APIToken = randToken()
	}
	if d.PairToken == "" {
		d.PairToken = randToken()
	}
	if d.WebBind == "" {
		d.WebBind = "0.0.0.0"
	}
	if d.WebPort == 0 {
		d.WebPort = 8443
	}
	if d.RDPTarget == "" {
		d.RDPTarget = "127.0.0.1:3389"
	}
	if d.MaxSessions <= 0 {
		d.MaxSessions = 5
	}
	if d.TokenTTLMinutes <= 0 {
		d.TokenTTLMinutes = 10
	}
	if d.WrapperStatusURL == "" {
		d.WrapperStatusURL = "http://127.0.0.1:8765/api/status"
	}
	if d.HistoryDays <= 0 {
		d.HistoryDays = 30
	}
	return s, s.save()
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.c
	c.AllowedCIDRs = append([]string(nil), s.c.AllowedCIDRs...)
	c.Nodes = append([]NodeConfig(nil), s.c.Nodes...)
	return c
}

func (s *Store) Update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.c
	fn(&s.c)
	if err := s.save(); err != nil {
		s.c = previous
		return fmt.Errorf("save configuration: %w", err)
	}
	return nil
}

func (s *Store) save() error {
	b, err := json.MarshalIndent(s.c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, b, 0o600)
}

func validateWrapperStatusURL(value string) error {
	u, err := url.ParseRequestURI(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("URL must be an HTTP(S) URL without credentials or a fragment")
	}
	return nil
}
