package main

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	netapi32                  = windows.NewLazySystemDLL("netapi32.dll")
	procNetUserGetLocalGroups = netapi32.NewProc("NetUserGetLocalGroups")
	procNetApiBufferFree      = netapi32.NewProc("NetApiBufferFree")
)

const localGroupName = "Administrators"

// SessionUser represents a logged-in manage user.
type SessionUser struct {
	Username string
	Domain   string
	IsAdmin  bool
	Password string
}

// manageSessions stores active manage sessions (token -> user).
var manageSessions = struct {
	mu sync.RWMutex
	m  map[string]*SessionUser
}{m: make(map[string]*SessionUser)}

// localGroupCache caches local group membership lookups.
var localGroupCache = struct {
	mu sync.RWMutex
	m  map[string]bool // key: "domain\\user" lowercased
}{m: make(map[string]bool)}

// isLocalGroupMember checks whether a domain/user is a member of the local Administrators group
// using NetUserGetLocalGroups (Windows API).
func isLocalGroupMember(domain, user string) bool {
	key := strings.ToLower(domain + "\\" + user)
	localGroupCache.mu.RLock()
	if v, ok := localGroupCache.m[key]; ok {
		localGroupCache.mu.RUnlock()
		return v
	}
	localGroupCache.mu.RUnlock()

	result := checkLocalGroupMembership(domain, user)
	localGroupCache.mu.Lock()
	localGroupCache.m[key] = result
	localGroupCache.mu.Unlock()
	return result
}

type localGroupInfo struct {
	name *uint16
}

// checkLocalGroupMembership calls NetUserGetLocalGroups to enumerate local groups for a user.
func checkLocalGroupMembership(domain, user string) bool {
	userPtr, err := windows.UTF16PtrFromString(user)
	if err != nil {
		log.Printf("NetUserGetLocalGroups: utf16 user: %v", err)
		return false
	}
	var domainPtr *uint16
	if domain != "" && domain != "." {
		dp, err := windows.UTF16PtrFromString(domain)
		if err != nil {
			log.Printf("NetUserGetLocalGroups: utf16 domain: %v", err)
			return false
		}
		domainPtr = dp
	}

	var buf *byte
	var entriesRead, totalEntries uint32
	const level = 0
	const flags = 0

	ret, _, _ := procNetUserGetLocalGroups.Call(
		uintptr(unsafe.Pointer(domainPtr)),
		uintptr(unsafe.Pointer(userPtr)),
		uintptr(level),
		uintptr(flags),
		uintptr(unsafe.Pointer(&buf)),
		uintptr(16*1024),
		uintptr(unsafe.Pointer(&entriesRead)),
		uintptr(unsafe.Pointer(&totalEntries)),
	)
	if ret != 0 {
		log.Printf("NetUserGetLocalGroups: ret=%d for %s\\%s", ret, domain, user)
		return false
	}
	if buf == nil {
		procNetApiBufferFree.Call(uintptr(unsafe.Pointer(buf)))
		return false
	}
	defer procNetApiBufferFree.Call(uintptr(unsafe.Pointer(buf)))

	const entrySize = unsafe.Sizeof(localGroupInfo{})
	ptr := uintptr(unsafe.Pointer(buf))
	found := false
	for i := uint32(0); i < entriesRead; i++ {
		entry := (*localGroupInfo)(unsafe.Pointer(ptr))
		if entry.name != nil {
			name := windows.UTF16PtrToString(entry.name)
			if strings.EqualFold(name, localGroupName) {
				found = true
				break
			}
		}
		ptr += entrySize
	}
	return found
}

// authenticateAD validates username/password against Windows AD/local accounts via LogonUserW,
// then verifies the user is a member of the local Administrators group.
func authenticateAD(username, password string) (*SessionUser, error) {
	domain, user := splitDomainUser(username)

	userPtr, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return nil, fmt.Errorf("invalid username: %w", err)
	}
	passwordPtr, err := windows.UTF16PtrFromString(password)
	if err != nil {
		return nil, fmt.Errorf("invalid password: %w", err)
	}
	var domainPtr *uint16
	if domain != "" && domain != "." {
		domainPtr, err = windows.UTF16PtrFromString(domain)
		if err != nil {
			return nil, fmt.Errorf("invalid domain: %w", err)
		}
	}

	var token windows.Token
	// Try LOGON32_LOGON_NETWORK = 3
	result, _, callErr := logonUserW.Call(
		uintptr(unsafe.Pointer(userPtr)),
		uintptr(unsafe.Pointer(domainPtr)),
		uintptr(unsafe.Pointer(passwordPtr)),
		3,
		0,
		uintptr(unsafe.Pointer(&token)),
	)
	if result == 0 {
		// Try LOGON32_LOGON_INTERACTIVE = 2
		result, _, callErr = logonUserW.Call(
			uintptr(unsafe.Pointer(userPtr)),
			uintptr(unsafe.Pointer(domainPtr)),
			uintptr(unsafe.Pointer(passwordPtr)),
			2,
			0,
			uintptr(unsafe.Pointer(&token)),
		)
		if result == 0 {
			return nil, fmt.Errorf("Windows logon failed: %w", callErr)
		}
	}
	defer token.Close()

	isAdmin := false
	if adminSid, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid); err == nil {
		if member, err := token.IsMember(adminSid); err == nil && member {
			isAdmin = true
		}
	}
	if !isAdmin && token.IsElevated() {
		isAdmin = true
	}
	if !isAdmin {
		isAdmin = isLocalGroupMember(domain, user)
	}

	return &SessionUser{
		Username: user,
		Domain:   domain,
		IsAdmin:  isAdmin,
		Password: password,
	}, nil
}

// splitDomainUser splits "DOMAIN\\user" or "user@domain" into domain and user.
func splitDomainUser(username string) (string, string) {
	if i := strings.IndexAny(username, `\/`); i >= 0 {
		return username[:i], username[i+1:]
	}
	if i := strings.Index(username, "@"); i >= 0 {
		return username[i+1:], username[:i]
	}
	return ".", username
}

// manageToken returns the session user for a bearer token, or nil if invalid/expired.
func manageToken(token string) *SessionUser {
	manageSessions.mu.RLock()
	defer manageSessions.mu.RUnlock()
	return manageSessions.m[token]
}

// setManageToken stores a session user under a token.
func setManageToken(token string, u *SessionUser) {
	manageSessions.mu.Lock()
	defer manageSessions.mu.Unlock()
	manageSessions.m[token] = u
}

// deleteManageToken removes a session token.
func deleteManageToken(token string) {
	manageSessions.mu.Lock()
	defer manageSessions.mu.Unlock()
	delete(manageSessions.m, token)
}

// clearManageSessions removes all manage sessions.
func clearManageSessions() {
	manageSessions.mu.Lock()
	defer manageSessions.mu.Unlock()
	manageSessions.m = make(map[string]*SessionUser)
}

// requireAdmin returns the session user if token is valid and user is admin.
func requireAdmin(token string) (*SessionUser, bool) {
	u := manageToken(token)
	return u, u != nil && u.IsAdmin
}
