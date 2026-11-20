package main

import (
	"fmt"
	"os/exec"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var logonUserW = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")

func validateWindowsCredentials(username, password string) error {
	domain := "."
	user := username
	if i := strings.IndexAny(username, `\/`); i >= 0 {
		domain, user = username[:i], username[i+1:]
		if domain == "" || user == "" {
			return fmt.Errorf("invalid username")
		}
	} else if strings.Contains(username, "@") {
		domain = ""
	}

	userPtr, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return err
	}
	passwordPtr, err := windows.UTF16PtrFromString(password)
	if err != nil {
		return err
	}
	var domainPtr *uint16
	if domain != "" {
		domainPtr, err = windows.UTF16PtrFromString(domain)
		if err != nil {
			return err
		}
	}

	var token windows.Token
	result, _, callErr := logonUserW.Call(
		uintptr(unsafe.Pointer(userPtr)),
		uintptr(unsafe.Pointer(domainPtr)),
		uintptr(unsafe.Pointer(passwordPtr)),
		3,
		0,
		uintptr(unsafe.Pointer(&token)),
	)
	if result == 0 {
		return fmt.Errorf("Windows logon failed: %w", callErr)
	}
	return token.Close()
}

const (
	tsKey  = `SYSTEM\CurrentControlSet\Control\Terminal Server`
	tcpKey = `SYSTEM\CurrentControlSet\Control\Terminal Server\WinStations\RDP-Tcp`
	rdpGrp = "Remote Desktop Users"
)

func regGet(path, name string) (uint32, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return 0, err
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	return uint32(v), err
}

func regSet(path, name string, v uint32) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetDWordValue(name, v)
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func RDPEnabled() bool { v, err := regGet(tsKey, "fDenyTSConnections"); return err == nil && v == 0 }

func SetRDPEnabled(on bool) error {
	var d uint32 = 1
	en := "no"
	if on {
		d, en = 0, "yes"
	}
	if err := regSet(tsKey, "fDenyTSConnections", d); err != nil {
		return err
	}
	_, err := run("netsh", "advfirewall", "firewall", "set", "rule", `group="remote desktop"`, "new", "enable="+en)
	return err
}

func RDPPort() int { v, _ := regGet(tcpKey, "PortNumber"); return int(v) }

// Changing the port needs a TermService restart to apply.
func SetRDPPort(p int) error {
	if err := regSet(tcpKey, "PortNumber", uint32(p)); err != nil {
		return err
	}
	run("netsh", "advfirewall", "firewall", "add", "rule", fmt.Sprintf("name=RDP-%d", p),
		"dir=in", "action=allow", "protocol=TCP", fmt.Sprintf("localport=%d", p))
	return nil
}

func NLAEnabled() bool { v, _ := regGet(tcpKey, "UserAuthentication"); return v == 1 }

func SetNLA(on bool) error {
	var v uint32
	if on {
		v = 1
	}
	return regSet(tcpKey, "UserAuthentication", v)
}

func RestartRDPService() (string, error) {
	return run("powershell", "-NoProfile", "-Command", "Restart-Service TermService -Force")
}

func Sessions() (string, error) { return run("query", "session") }

func LogoffSession(id int) (string, error) { return run("logoff", fmt.Sprint(id)) }

func ListRDPUsers() (string, error) { return run("net", "localgroup", rdpGrp) }

func AddRDPUser(u string) (string, error) { return run("net", "localgroup", rdpGrp, u, "/add") }

func DelRDPUser(u string) (string, error) { return run("net", "localgroup", rdpGrp, u, "/delete") }
