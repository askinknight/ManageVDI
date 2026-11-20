package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const historySampleInterval = 30 * time.Second
const maxHistoryChartSamples = 2000

type WrapperSample struct {
	CapturedAt         time.Time `json:"captured_at"`
	Reachable          bool      `json:"reachable"`
	Error              string    `json:"error,omitempty"`
	App                string    `json:"app,omitempty"`
	Version            string    `json:"version,omitempty"`
	Status             string    `json:"status,omitempty"`
	ReportedAt         string    `json:"reported_at,omitempty"`
	UptimeSeconds      int64     `json:"uptime_seconds,omitempty"`
	OSVersion          string    `json:"os_version,omitempty"`
	Is64BitOS          bool      `json:"is_64_bit_os"`
	Is64BitProcess     bool      `json:"is_64_bit_process"`
	ServiceStatus      string    `json:"service_status,omitempty"`
	ServiceRunning     bool      `json:"service_running"`
	TermsrvVersion     string    `json:"termsrv_version,omitempty"`
	WrapperState       string    `json:"wrapper_state,omitempty"`
	WrapperInstalled   bool      `json:"wrapper_installed"`
	WrapperVersion     string    `json:"wrapper_version,omitempty"`
	WrapperPath        string    `json:"wrapper_path,omitempty"`
	ListenerStatus     string    `json:"listener_status,omitempty"`
	ListenerListening  bool      `json:"listener_listening"`
	ListenerPort       int       `json:"listener_port,omitempty"`
	RDPPort            int       `json:"rdp_port,omitempty"`
	AllowRemoteDesktop bool      `json:"allow_remote_desktop"`
	SingleSession      bool      `json:"single_session_per_user"`
	HideLastUser       bool      `json:"hide_last_user"`
	MaxConnections     int       `json:"max_connections"`
}

type wrapperResponse struct {
	App           string `json:"app"`
	Version       string `json:"version"`
	Status        string `json:"status"`
	Timestamp     string `json:"timestamp"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
	System        struct {
		OSVersion      string `json:"osVersion"`
		Is64BitOS      bool   `json:"is64BitOs"`
		Is64BitProcess bool   `json:"is64BitProcess"`
	} `json:"system"`
	Service struct {
		Status         string `json:"status"`
		IsRunning      bool   `json:"isRunning"`
		TermsrvVersion string `json:"termsrvVersion"`
	} `json:"service"`
	Wrapper struct {
		State       string `json:"state"`
		IsInstalled bool   `json:"isInstalled"`
		Version     string `json:"version"`
		Path        string `json:"wrapperPath"`
	} `json:"wrapper"`
	Listener struct {
		IsListening bool   `json:"isListening"`
		Status      string `json:"status"`
		Port        int    `json:"port"`
	} `json:"listener"`
	Settings struct {
		RDPPort            int  `json:"rdpPort"`
		AllowRemoteDesktop bool `json:"allowRemoteDesktop"`
		SingleSession      bool `json:"singleSessionPerUser"`
		HideLastUser       bool `json:"dontDisplayLastUser"`
		MaxConnections     int  `json:"maxConnections"`
	} `json:"settings"`
}

type StatusHistory struct {
	mu             sync.RWMutex
	cfg            *Store
	path           string
	samples        []WrapperSample
	client         *http.Client
	lastCompaction time.Time
	cancel         context.CancelFunc
	done           chan struct{}
}

func NewStatusHistory(cfg *Store) (*StatusHistory, error) {
	dir := filepath.Join(os.Getenv("ProgramData"), "WebRDPAgent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create status history directory: %w", err)
	}
	h := &StatusHistory{
		cfg:  cfg,
		path: filepath.Join(dir, "status-history.jsonl"),
		client: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	if err := h.load(); err != nil {
		return nil, err
	}
	return h, nil
}

func (h *StatusHistory) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.done = make(chan struct{})
	go func() {
		defer close(h.done)
		h.pollAndStore()
		ticker := time.NewTicker(historySampleInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.pollAndStore()
			}
		}
	}()
}

func (h *StatusHistory) Stop() {
	if h.cancel == nil {
		return
	}
	h.cancel()
	<-h.done
	h.cancel = nil
}

func (h *StatusHistory) pollAndStore() {
	sample := h.fetch()
	if err := h.append(sample); err != nil {
		log.Printf("store RDP Wrapper status sample: %v", err)
	}
}

func (h *StatusHistory) fetch() WrapperSample {
	sample := WrapperSample{CapturedAt: time.Now().UTC()}
	target := h.cfg.Get().WrapperStatusURL
	if err := validateWrapperStatusURL(target); err != nil {
		sample.Error = "invalid configured status URL: " + err.Error()
		return sample
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		sample.Error = "create status request: " + err.Error()
		return sample
	}
	resp, err := h.client.Do(req)
	if err != nil {
		sample.Error = "request status: " + err.Error()
		return sample
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		sample.Error = fmt.Sprintf("status endpoint returned HTTP %d", resp.StatusCode)
		return sample
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		sample.Error = "read status response: " + err.Error()
		return sample
	}
	if len(data) > 1<<20 {
		sample.Error = "status response exceeds 1 MB"
		return sample
	}
	var body wrapperResponse
	if err := json.Unmarshal(data, &body); err != nil {
		sample.Error = "decode status response: " + err.Error()
		return sample
	}
	if strings.TrimSpace(body.Status) == "" && strings.TrimSpace(body.App) == "" {
		sample.Error = "status response is missing app and status"
		return sample
	}
	sample.Reachable = true
	sample.App = body.App
	sample.Version = body.Version
	sample.Status = body.Status
	sample.ReportedAt = body.Timestamp
	sample.UptimeSeconds = body.UptimeSeconds
	sample.OSVersion = body.System.OSVersion
	sample.Is64BitOS = body.System.Is64BitOS
	sample.Is64BitProcess = body.System.Is64BitProcess
	sample.ServiceStatus = body.Service.Status
	sample.ServiceRunning = body.Service.IsRunning
	sample.TermsrvVersion = body.Service.TermsrvVersion
	sample.WrapperState = body.Wrapper.State
	sample.WrapperInstalled = body.Wrapper.IsInstalled
	sample.WrapperVersion = body.Wrapper.Version
	sample.WrapperPath = body.Wrapper.Path
	sample.ListenerStatus = body.Listener.Status
	sample.ListenerListening = body.Listener.IsListening
	sample.ListenerPort = body.Listener.Port
	sample.RDPPort = body.Settings.RDPPort
	sample.AllowRemoteDesktop = body.Settings.AllowRemoteDesktop
	sample.SingleSession = body.Settings.SingleSession
	sample.HideLastUser = body.Settings.HideLastUser
	sample.MaxConnections = body.Settings.MaxConnections
	if sample.RDPPort == 0 {
		sample.RDPPort = body.Listener.Port
	}
	return sample
}

func (h *StatusHistory) append(sample WrapperSample) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	line, err := json.Marshal(sample)
	if err != nil {
		return fmt.Errorf("encode sample: %w", err)
	}
	file, err := os.OpenFile(h.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open history: %w", err)
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return fmt.Errorf("write history: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close history: %w", err)
	}
	h.samples = append(h.samples, sample)
	before := len(h.samples)
	h.pruneLocked(time.Now().AddDate(0, 0, -h.cfg.Get().HistoryDays))
	if len(h.samples) < before && time.Since(h.lastCompaction) >= time.Hour {
		if err := h.writeLocked(); err != nil {
			return err
		}
		h.lastCompaction = time.Now()
	}
	return nil
}

func (h *StatusHistory) Samples(days int) []WrapperSample {
	cutoff := time.Now().AddDate(0, 0, -days)
	h.mu.RLock()
	defer h.mu.RUnlock()
	start := 0
	for start < len(h.samples) && h.samples[start].CapturedAt.Before(cutoff) {
		start++
	}
	return append([]WrapperSample(nil), h.samples[start:]...)
}

func downsampleHistory(samples []WrapperSample, limit int) []WrapperSample {
	if limit < 1 {
		return nil
	}
	if len(samples) <= limit {
		return samples
	}
	if limit == 1 {
		return samples[len(samples)-1:]
	}
	selected := make(map[int]struct{}, limit)
	anomalies := []int{0, len(samples) - 1}
	for i := 1; i < len(samples); i++ {
		previous, current := samples[i-1], samples[i]
		if !current.Reachable ||
			previous.Reachable != current.Reachable ||
			previous.ServiceRunning != current.ServiceRunning ||
			previous.ListenerListening != current.ListenerListening {
			anomalies = append(anomalies, i-1, i)
		}
	}
	anomalies = uniqueSortedIndices(anomalies)
	if len(anomalies) > limit {
		for i := 0; i < limit; i++ {
			selected[anomalies[i*(len(anomalies)-1)/(limit-1)]] = struct{}{}
		}
	} else {
		for _, index := range anomalies {
			selected[index] = struct{}{}
		}
		remaining := limit - len(selected)
		if remaining > 0 {
			for i := 0; i < remaining; i++ {
				index := i * (len(samples) - 1) / max(remaining-1, 1)
				selected[index] = struct{}{}
			}
		}
	}
	indices := make([]int, 0, len(selected))
	for index := range selected {
		indices = append(indices, index)
	}
	indices = uniqueSortedIndices(indices)
	result := make([]WrapperSample, 0, len(indices))
	for _, index := range indices {
		result = append(result, samples[index])
	}
	return result
}

func uniqueSortedIndices(indices []int) []int {
	sort.Ints(indices)
	result := indices[:0]
	for _, index := range indices {
		if len(result) == 0 || result[len(result)-1] != index {
			result = append(result, index)
		}
	}
	return result
}

func (h *StatusHistory) SetRetention(days int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked(time.Now().AddDate(0, 0, -days))
	if err := h.writeLocked(); err != nil {
		return err
	}
	h.lastCompaction = time.Now()
	return nil
}

func (h *StatusHistory) load() error {
	file, err := os.Open(h.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open status history: %w", err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		var sample WrapperSample
		if err := json.Unmarshal(scanner.Bytes(), &sample); err != nil {
			return fmt.Errorf("decode status history line %d: %w", lineNumber, err)
		}
		if !sample.CapturedAt.IsZero() {
			h.samples = append(h.samples, sample)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read status history: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close status history: %w", err)
	}
	h.mu.Lock()
	h.pruneLocked(time.Now().AddDate(0, 0, -h.cfg.Get().HistoryDays))
	err = h.writeLocked()
	h.lastCompaction = time.Now()
	h.mu.Unlock()
	if err != nil {
		return fmt.Errorf("prune status history: %w", err)
	}
	return nil
}

func (h *StatusHistory) pruneLocked(cutoff time.Time) {
	start := 0
	for start < len(h.samples) && h.samples[start].CapturedAt.Before(cutoff) {
		start++
	}
	if start > 0 {
		h.samples = append([]WrapperSample(nil), h.samples[start:]...)
	}
}

func (h *StatusHistory) writeLocked() error {
	file, err := os.CreateTemp(filepath.Dir(h.path), "history-*.tmp")
	if err != nil {
		return fmt.Errorf("create history temp file: %w", err)
	}
	tmp := file.Name()
	defer func() {
		if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
			log.Printf("remove temporary history file: %v", err)
		}
	}()
	for _, sample := range h.samples {
		line, err := json.Marshal(sample)
		if err != nil {
			file.Close()
			return fmt.Errorf("encode history sample: %w", err)
		}
		if _, err := file.Write(append(line, '\n')); err != nil {
			file.Close()
			return fmt.Errorf("write history temp file: %w", err)
		}
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close history temp file: %w", err)
	}
	if err := os.Rename(tmp, h.path); err != nil {
		backup := tmp + ".old"
		if moveErr := os.Rename(h.path, backup); moveErr != nil {
			return fmt.Errorf("replace history file: %w", err)
		}
		if moveErr := os.Rename(tmp, h.path); moveErr != nil {
			if restoreErr := os.Rename(backup, h.path); restoreErr != nil {
				return fmt.Errorf("replace history file: %v; restore previous file: %w", moveErr, restoreErr)
			}
			return fmt.Errorf("replace history file: %w", moveErr)
		}
		if removeErr := os.Remove(backup); removeErr != nil {
			return fmt.Errorf("remove old history file: %w", removeErr)
		}
	}
	return nil
}
