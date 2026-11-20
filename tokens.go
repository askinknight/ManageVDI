package main

import (
	"sync"
	"time"
)

// Short-lived connect tokens. The browser client sends one as RDCleanPath "proxy_auth".
type Tokens struct {
	mu sync.Mutex
	m  map[string]time.Time
}

func NewTokens() *Tokens { return &Tokens{m: map[string]time.Time{}} }

func (t *Tokens) New(ttl time.Duration) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for k, exp := range t.m {
		if now.After(exp) {
			delete(t.m, k)
		}
	}
	tok := randToken()
	t.m[tok] = now.Add(ttl)
	return tok
}

func (t *Tokens) Valid(tok string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	exp, ok := t.m[tok]
	return ok && time.Now().Before(exp)
}
