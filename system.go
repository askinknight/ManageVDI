package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// UserSessionInfo holds details of a user session.
type UserSessionInfo struct {
	ID          int    `json:"id"`
	SessionName string `json:"session_name"`
	Username    string `json:"username"`
	Domain      string `json:"domain"`
	State       string `json:"state"`
	IsActive    bool   `json:"is_active"`
}

// SystemStats holds real-time machine stats.
type SystemStats struct {
	CPUPercent     float64           `json:"cpu_percent"`
	MemoryTotalMB  uint64            `json:"memory_total_mb"`
	MemoryUsedMB   uint64            `json:"memory_used_mb"`
	MemoryPercent  float64           `json:"memory_percent"`
	DiskTotalGB    uint64            `json:"disk_total_gb"`
	DiskUsedGB     uint64            `json:"disk_used_gb"`
	DiskPercent    float64           `json:"disk_percent"`
	UptimeSeconds  uint64            `json:"uptime_seconds"`
	Uptime         string            `json:"uptime"`
	Hostname       string            `json:"hostname"`
	OSVersion      string            `json:"os_version"`
	OSRelease      string            `json:"os_release"`
	OSBuild        string            `json:"os_build"`
	OSArchitecture string            `json:"os_architecture"`
	RDPPort        int               `json:"rdp_port"`
	RDPEnabled     bool              `json:"rdp_enabled"`
	NLAEnabled     bool              `json:"nla_enabled"`
	ActiveSessions int               `json:"active_sessions"`
	TotalSessions  int               `json:"total_sessions"`
	Disconnected   int               `json:"disconnected"`
	Idle           int               `json:"idle"`
	SessionsList   []UserSessionInfo `json:"sessions_list"`
}

// EventLogEntry is a compact, safe-to-display representation of a Windows
// event. Message text is truncated at the source so the management API does
// not return arbitrarily large event payloads.
type EventLogEntry struct {
	TimeCreated string `json:"time_created"`
	Level       string `json:"level"`
	Provider    string `json:"provider"`
	EventID     int    `json:"event_id"`
	LogName     string `json:"log_name"`
	Message     string `json:"message"`
}

// InstalledApplication is an installed machine-wide program listed in the
// Windows Uninstall registry keys.
type InstalledApplication struct {
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Publisher   string `json:"publisher,omitempty"`
	InstalledOn string `json:"installed_on,omitempty"`
}

// RecentWindowsEvents returns real events from the Application and System
// logs. PowerShell is used here because Get-WinEvent handles both modern and
// classic event providers without the legacy Event Log API limitations.
func RecentWindowsEvents(limit int) ([]EventLogEntry, error) {
	if limit < 1 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	script := fmt.Sprintf(`$max=%d; $items=Get-WinEvent -LogName @('System','Application') -MaxEvents $max -ErrorAction SilentlyContinue | Sort-Object TimeCreated -Descending | Select-Object -First $max | ForEach-Object { $message=($_.Message -replace '[\r\n]+',' '); if($message.Length -gt 600){$message=$message.Substring(0,600)+'…'}; [PSCustomObject]@{time_created=$_.TimeCreated.ToUniversalTime().ToString('o'); level=$_.LevelDisplayName; provider=$_.ProviderName; event_id=[int]$_.Id; log_name=$_.LogName; message=$message} }; @($items) | ConvertTo-Json -Compress`, limit)
	out, err := run("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	if err != nil {
		return nil, fmt.Errorf("query Windows event log: %s: %w", strings.TrimSpace(out), err)
	}
	if strings.TrimSpace(out) == "" {
		return []EventLogEntry{}, nil
	}
	var events []EventLogEntry
	if err := json.Unmarshal([]byte(out), &events); err != nil {
		return nil, fmt.Errorf("decode Windows event log: %w", err)
	}
	return events, nil
}

// InstalledApplications enumerates the 32-bit and 64-bit machine-wide
// uninstall registry keys. It deliberately excludes Windows components.
func InstalledApplications() ([]InstalledApplication, error) {
	paths := []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY}
	seen := make(map[string]bool)
	apps := make([]InstalledApplication, 0)
	var firstErr error
	for _, view := range paths {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, registry.READ|view)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		names, err := key.ReadSubKeyNames(-1)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		for _, subName := range names {
			sub, err := registry.OpenKey(key, subName, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			name, _, nameErr := sub.GetStringValue("DisplayName")
			component, _, componentErr := sub.GetIntegerValue("SystemComponent")
			if nameErr != nil || strings.TrimSpace(name) == "" || (componentErr == nil && component == 1) {
				sub.Close()
				continue
			}
			version, _, _ := sub.GetStringValue("DisplayVersion")
			publisher, _, _ := sub.GetStringValue("Publisher")
			installedOn, _, _ := sub.GetStringValue("InstallDate")
			sub.Close()
			if len(installedOn) == 8 {
				installedOn = installedOn[:4] + "-" + installedOn[4:6] + "-" + installedOn[6:]
			}
			app := InstalledApplication{Name: strings.TrimSpace(name), Version: strings.TrimSpace(version), Publisher: strings.TrimSpace(publisher), InstalledOn: installedOn}
			id := strings.ToLower(app.Name + "\x00" + app.Version + "\x00" + app.Publisher)
			if !seen[id] {
				seen[id] = true
				apps = append(apps, app)
			}
		}
		key.Close()
	}
	if len(apps) == 0 && firstErr != nil {
		return nil, fmt.Errorf("read installed applications: %w", firstErr)
	}
	sort.Slice(apps, func(i, j int) bool { return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name) })
	return apps, nil
}

type cpuSample struct {
	idle  time.Duration
	total time.Duration
}

var (
	lastCPU   cpuSample
	lastCPUmu sync.Mutex
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetTickCount64       = kernel32.NewProc("GetTickCount64")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")

	wtsapi32                  = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSEnumerateSessionsW = wtsapi32.NewProc("WTSEnumerateSessionsW")
	procWTSQuerySessionInfoW  = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory         = wtsapi32.NewProc("WTSFreeMemory")
	procWTSDisconnectSession  = wtsapi32.NewProc("WTSDisconnectSession")
	procWTSLogoffSession      = wtsapi32.NewProc("WTSLogoffSession")
)

// memoryStatusEx matches the exact 64-byte Windows MEMORYSTATUSEX struct.
type memoryStatusEx struct {
	dwLength                uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullPageFileTotal        uint64
	ullPageFileAvail        uint64
	ullVirtualTotal         uint64
	ullVirtualAvail         uint64
	ullExtendedVirtualAvail uint64
}

// wtsSessionInfo matches Windows WTS_SESSION_INFOW (24 bytes on 64-bit).
type wtsSessionInfo struct {
	SessionId      uint32
	Pad0           uint32
	WinStationName *uint16
	State          uint32
	Pad1           uint32
}

// QueryWindowsSessions retrieves real user sessions using Windows Terminal Services API.
func QueryWindowsSessions() (list []UserSessionInfo, active, total, idle, disconnected int) {
	var pSessionInfo uintptr
	var count uint32

	r, _, _ := procWTSEnumerateSessionsW.Call(
		0, // WTS_CURRENT_SERVER_HANDLE
		0,
		1,
		uintptr(unsafe.Pointer(&pSessionInfo)),
		uintptr(unsafe.Pointer(&count)),
	)

	if r != 0 && pSessionInfo != 0 {
		defer procWTSFreeMemory.Call(pSessionInfo)
		itemSize := unsafe.Sizeof(wtsSessionInfo{})

		for i := uint32(0); i < count; i++ {
			info := (*wtsSessionInfo)(unsafe.Pointer(pSessionInfo + uintptr(i)*itemSize))
			winStation := ""
			if info.WinStationName != nil {
				winStation = windows.UTF16PtrToString(info.WinStationName)
			}

			// Query Username (WTSUserName = 5)
			var pUser uintptr
			var bytesUser uint32
			procWTSQuerySessionInfoW.Call(0, uintptr(info.SessionId), 5, uintptr(unsafe.Pointer(&pUser)), uintptr(unsafe.Pointer(&bytesUser)))
			userName := ""
			if pUser != 0 {
				userName = windows.UTF16PtrToString((*uint16)(unsafe.Pointer(pUser)))
				procWTSFreeMemory.Call(pUser)
			}

			// Query Domain (WTSDomainName = 7)
			var pDomain uintptr
			var bytesDomain uint32
			procWTSQuerySessionInfoW.Call(0, uintptr(info.SessionId), 7, uintptr(unsafe.Pointer(&pDomain)), uintptr(unsafe.Pointer(&bytesDomain)))
			domainName := ""
			if pDomain != 0 {
				domainName = windows.UTF16PtrToString((*uint16)(unsafe.Pointer(pDomain)))
				procWTSFreeMemory.Call(pDomain)
			}

			// Ignore listener sockets (state 6) and pure system services with no user
			if info.State == 6 || strings.EqualFold(winStation, "services") {
				continue
			}

			// Only count sessions that have an actual user or are active/connected
			if userName == "" && info.State != 0 && info.State != 1 {
				continue
			}

			stateStr := "Disconnected"
			isActive := false
			switch info.State {
			case 0, 1, 2: // WTSActive, WTSConnected, WTSConnectQuery
				stateStr = "Active"
				isActive = true
				active++
			case 4: // WTSDisconnected
				stateStr = "Disconnected"
				disconnected++
			case 5: // WTSIdle
				stateStr = "Idle"
				idle++
			default:
				stateStr = "Disconnected"
				disconnected++
			}
			total++

			if userName == "" {
				userName = "Console"
			}
			if winStation == "" {
				winStation = fmt.Sprintf("Session#%d", info.SessionId)
			}

			list = append(list, UserSessionInfo{
				ID:          int(info.SessionId),
				SessionName: winStation,
				Username:    userName,
				Domain:      domainName,
				State:       stateStr,
				IsActive:    isActive,
			})
		}

		if len(list) > 0 {
			return list, active, total, idle, disconnected
		}
	}

	// Fallback to quser / query session if WTSEnumerateSessions returned empty
	out, err := run("quser")
	if err == nil && strings.TrimSpace(out) != "" {
		l, a, t, idl, d := parseSessionsFallback(out)
		if len(l) > 0 {
			return l, a, t, idl, d
		}
	}
	out, _ = Sessions()
	return parseSessionsFallback(out)
}

func parseSessionsFallback(out string) (list []UserSessionInfo, active, total, idle, disconnected int) {
	lines := strings.Split(out, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "SESSION") || strings.HasPrefix(line, "USER") || strings.HasPrefix(line, "---") {
			continue
		}
		line = strings.TrimPrefix(line, ">")
		line = strings.TrimSpace(line)
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "listen") || strings.Contains(lower, "services") {
			continue
		}

		// Find the numeric session ID
		idIdx := -1
		id := 0
		for i, f := range fields {
			if n, err := strconv.Atoi(f); err == nil && n >= 0 && n < 65535 {
				idIdx = i
				id = n
				break
			}
		}
		if idIdx < 1 || idIdx >= len(fields) {
			continue
		}

		state := "Active"
		if idIdx+1 < len(fields) {
			state = fields[idIdx+1]
		}

		user := ""
		sessName := ""
		if idIdx == 1 {
			user = fields[0]
			sessName = fmt.Sprintf("Session#%d", id)
		} else if idIdx >= 2 {
			sessName = fields[0]
			user = fields[1]
		}

		isActive := false
		stLower := strings.ToLower(state)
		if strings.Contains(stLower, "act") || strings.Contains(stLower, "conn") {
			state = "Active"
			isActive = true
			active++
		} else if strings.Contains(stLower, "disc") {
			state = "Disconnected"
			disconnected++
		} else if strings.Contains(stLower, "idle") {
			state = "Idle"
			idle++
		} else {
			state = "Active"
			isActive = true
			active++
		}
		total++

		list = append(list, UserSessionInfo{
			ID:          id,
			SessionName: sessName,
			Username:    user,
			Domain:      "",
			State:       state,
			IsActive:    isActive,
		})
	}
	return list, active, total, idle, disconnected
}

// GetSystemStats gathers real machine statistics.
func GetSystemStats() SystemStats {
	s := SystemStats{}

	if h, err := os.Hostname(); err == nil {
		s.Hostname = h
	}

	var mem memoryStatusEx
	mem.dwLength = uint32(unsafe.Sizeof(mem))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem))); r != 0 {
		s.MemoryTotalMB = mem.ullTotalPhys / 1024 / 1024
		used := mem.ullTotalPhys - mem.ullAvailPhys
		s.MemoryUsedMB = used / 1024 / 1024
		if mem.ullTotalPhys > 0 {
			s.MemoryPercent = float64(used) / float64(mem.ullTotalPhys) * 100
		}
	}

	diskPtr, _ := windows.UTF16PtrFromString(`C:\`)
	var freeBytes, totalBytes int64
	if r, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(diskPtr)),
		uintptr(unsafe.Pointer(&freeBytes)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(0),
	); r != 0 {
		s.DiskTotalGB = uint64(totalBytes) / 1024 / 1024 / 1024
		used := uint64(totalBytes) - uint64(freeBytes)
		s.DiskUsedGB = used / 1024 / 1024 / 1024
		if uint64(totalBytes) > 0 {
			s.DiskPercent = float64(used) / float64(uint64(totalBytes)) * 100
		}
	}

	if upt, _, _ := procGetTickCount64.Call(); upt != 0 {
		s.UptimeSeconds = uint64(upt)
		s.Uptime = formatDurationSeconds(int64(s.UptimeSeconds / 1000))
	}

	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if val, _, err := k.GetStringValue("ProductName"); err == nil {
			s.OSVersion = val
		}
		if val, _, err := k.GetStringValue("DisplayVersion"); err == nil {
			s.OSRelease = val
		}
		if val, _, err := k.GetStringValue("CurrentBuildNumber"); err == nil {
			s.OSBuild = val
		}
	}
	// GOARCH describes the native agent build and is a dependable fallback.
	// The Windows environment value gives the operating system architecture
	// when the service is run from a 32-bit process.
	s.OSArchitecture = os.Getenv("PROCESSOR_ARCHITECTURE")
	if s.OSArchitecture == "" {
		s.OSArchitecture = runtime.GOARCH
	}

	s.RDPPort = RDPPort()
	s.RDPEnabled = RDPEnabled()
	s.NLAEnabled = NLAEnabled()

	sessList, act, tot, idl, disc := QueryWindowsSessions()
	s.SessionsList = sessList
	s.ActiveSessions = act
	s.TotalSessions = tot
	s.Idle = idl
	s.Disconnected = disc

	s.CPUPercent = calcCPUPercent()

	return s
}

func calcCPUPercent() float64 {
	lastCPUmu.Lock()
	defer lastCPUmu.Unlock()

	idle1, kern1, user1 := readCPUTimes()
	time.Sleep(100 * time.Millisecond)
	idle2, kern2, user2 := readCPUTimes()

	idleDelta := idle2 - idle1
	kernDelta := kern2 - kern1
	userDelta := user2 - user1

	totalDelta := kernDelta + userDelta
	if totalDelta <= 0 {
		lastCPU = cpuSample{idle: idle2, total: totalDelta}
		return 0
	}
	busyDelta := totalDelta - idleDelta
	pct := float64(busyDelta) / float64(totalDelta) * 100
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	lastCPU = cpuSample{idle: idle2, total: totalDelta}
	return pct
}

func readCPUTimes() (idle, kernel, user time.Duration) {
	var idleT, kernT, userT windows.Filetime
	if r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idleT)),
		uintptr(unsafe.Pointer(&kernT)),
		uintptr(unsafe.Pointer(&userT)),
	); r == 0 {
		return 0, 0, 0
	}
	return filetimeToDuration(idleT), filetimeToDuration(kernT), filetimeToDuration(userT)
}

func filetimeToDuration(ft windows.Filetime) time.Duration {
	nanos := int64(ft.HighDateTime)<<32 + int64(ft.LowDateTime)
	return time.Duration(nanos * 100)
}

func formatDurationSeconds(sec int64) string {
	days := sec / 86400
	sec %= 86400
	hours := sec / 3600
	sec %= 3600
	mins := sec / 60
	sec %= 60
	if days > 0 {
		return fmt.Sprintf("%d days, %d hours, %d mins", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%d hours, %d mins", hours, mins)
	}
	return fmt.Sprintf("%d mins, %d secs", mins, sec)
}

// WrapperStatus holds real wrapper status fetched from the configured wrapper URL.
type WrapperStatus struct {
	App              string `json:"app"`
	Version          string `json:"version"`
	Status           string `json:"status"`
	UptimeSeconds    int64  `json:"uptimeSeconds"`
	SystemOS         string `json:"systemOS"`
	ServiceStatus    string `json:"serviceStatus"`
	ServiceRun       bool   `json:"serviceRun"`
	ListenerRun      bool   `json:"listenerRun"`
	ListenerPort     int    `json:"listenerPort"`
	RDPPort          int    `json:"rdpPort"`
	WrapperState     string `json:"wrapperState"`
	WrapperInstalled bool   `json:"wrapperInstalled"`
}

// FetchWrapperStatus fetches real wrapper status from the configured wrapper URL.
func FetchWrapperStatus(u string) WrapperStatus {
	w := WrapperStatus{}
	if u == "" {
		return w
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(u)
	if err != nil {
		return w
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(resp.Body).Decode(&w)
	}
	return w
}

// DisconnectUserSession disconnects an active Windows session without logging off the user.
func DisconnectUserSession(id int) error {
	if procWTSDisconnectSession != nil && procWTSDisconnectSession.Find() == nil {
		r, _, _ := procWTSDisconnectSession.Call(0, uintptr(id), 0)
		if r != 0 {
			return nil
		}
	}
	out, err := run("tsdiscon", fmt.Sprint(id))
	if err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(out), err)
	}
	return nil
}

// LogoffUserSession logs off a Windows user session.
func LogoffUserSession(id int) error {
	if procWTSLogoffSession != nil && procWTSLogoffSession.Find() == nil {
		r, _, _ := procWTSLogoffSession.Call(0, uintptr(id), 0)
		if r != 0 {
			return nil
		}
	}
	out, err := run("logoff", fmt.Sprint(id))
	if err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(out), err)
	}
	return nil
}
