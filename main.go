package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const svcName = "WebRDPAgent"

func startAll() (stop func()) {
	logFile, err := openAgentLog()
	if err != nil {
		log.Printf("open agent log: %v", err)
	} else {
		log.SetOutput(logFile)
		log.Printf("WebRDP Agent starting")
	}
	cfg, err := LoadConfig()
	if err != nil {
		log.Fatal(err)
	}
	gw := NewGateway(cfg)
	if err := gw.Start(); err != nil {
		log.Println("web gateway:", err)
	}
	history, err := NewStatusHistory(cfg)
	if err != nil {
		log.Printf("status history unavailable: %v", err)
	} else {
		history.Start()
	}
	api := &http.Server{Addr: cfg.Get().APIAddr, Handler: NewAPI(cfg, gw, history)}
	go func() {
		if err := api.ListenAndServe(); err != http.ErrServerClosed {
			log.Println("api:", err)
		}
	}()
	return func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		api.Shutdown(ctx)
		gw.Stop()
		if history != nil {
			history.Stop()
		}
		if logFile != nil {
			logFile.Close()
		}
	}
}

func openAgentLog() (*os.File, error) {
	dir := filepath.Join(os.Getenv("ProgramData"), "WebRDPAgent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, "webrdp.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

type handler struct{}

func (handler) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending}
	stop := startAll()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for c := range req {
		switch c.Cmd {
		case svc.Interrogate:
			st <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			st <- svc.Status{State: svc.StopPending}
			stop()
			return false, 0
		}
	}
	return false, 0
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func removeService(m *mgr.Mgr) error {
	s, err := m.OpenService(svcName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return waitForServiceRemoval(m)
	}
	if err != nil {
		return err
	}

	if err := stopService(s); err != nil {
		s.Close()
		return err
	}
	if err := s.Delete(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		s.Close()
		return err
	}
	if err := s.Close(); err != nil {
		return err
	}
	return waitForServiceRemoval(m)
}

func stopService(s *mgr.Service) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		status, err := s.Query()
		if err != nil {
			return fmt.Errorf("query service status: %w", err)
		}
		switch status.State {
		case svc.Stopped:
			return nil
		case svc.StopPending, svc.StartPending:
			// Wait for the in-flight transition before sending another control.
		default:
			if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
				return fmt.Errorf("stop service: %w", err)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s service to stop", svcName)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func waitForServiceRemoval(m *mgr.Mgr) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		s, err := m.OpenService(svcName)
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		if err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return fmt.Errorf("wait for service removal: %w", err)
		}
		if s != nil {
			if err := s.Close(); err != nil {
				return fmt.Errorf("close service handle: %w", err)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s service removal", svcName)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func serviceRunning() (bool, error) {
	m, err := mgr.Connect()
	if err != nil {
		return false, fmt.Errorf("connect to Windows service manager: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("query %s service: %w", svcName, err)
	}
	defer s.Close()
	status, err := s.Query()
	if err != nil {
		return false, fmt.Errorf("query %s service status: %w", svcName, err)
	}
	return status.State == svc.Running, nil
}

func waitForServiceStart(s *mgr.Service) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		status, err := s.Query()
		if err != nil {
			return fmt.Errorf("query service startup status: %w", err)
		}
		switch status.State {
		case svc.Running:
			return nil
		case svc.Stopped:
			return fmt.Errorf("%s service stopped during startup", svcName)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s service to start", svcName)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func elevate(args string) error {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	parameters, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, file, parameters, nil, windows.SW_NORMAL); err != nil {
		return fmt.Errorf("start elevated installer (approve the Windows UAC prompt): %w", err)
	}
	return nil
}

func showMessage(title, message string, icon uint32) {
	titlePtr, titleErr := windows.UTF16PtrFromString(title)
	messagePtr, messageErr := windows.UTF16PtrFromString(message)
	if titleErr != nil || messageErr != nil {
		return
	}
	_, _ = windows.MessageBox(0, messagePtr, titlePtr, windows.MB_OK|icon|windows.MB_SETFOREGROUND)
}

func openManagePage() error {
	cfg, err := LoadConfig()
	port := 8443
	if err == nil {
		port = cfg.Get().WebPort
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	url, err := windows.UTF16PtrFromString(fmt.Sprintf("https://127.0.0.1:%d/manage/", port))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, url, nil, nil, windows.SW_SHOWNORMAL)
}

func installService() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	programFiles := os.Getenv("ProgramFiles")
	if programFiles == "" {
		return fmt.Errorf("ProgramFiles environment variable is unavailable")
	}
	dir := filepath.Join(programFiles, "WebRDPAgent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create service directory: %w", err)
	}
	dst := filepath.Join(dir, "webrdp-agent.exe")
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to Windows service manager (run as administrator): %w", err)
	}
	defer m.Disconnect()
	if err := removeService(m); err != nil {
		return fmt.Errorf("replace existing service: %w", err)
	}
	samePath, err := filepath.Abs(exe)
	if err != nil {
		return err
	}
	destinationPath, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Clean(samePath), filepath.Clean(destinationPath)) {
		if err := copyFile(exe, dst); err != nil {
			return fmt.Errorf("copy service executable: %w", err)
		}
	}
	s, err := m.CreateService(svcName, dst, mgr.Config{DisplayName: "Inet VDI", StartType: mgr.StartAutomatic})
	if err != nil {
		return fmt.Errorf("register Windows service: %w", err)
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		return fmt.Errorf("start Windows service: %w", err)
	}
	if err := waitForServiceStart(s); err != nil {
		return err
	}
	return nil
}

func main() {
	if is, _ := svc.IsWindowsService(); is {
		svc.Run(svcName, handler{})
		return
	}
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if cmd == "" {
		running, err := serviceRunning()
		if err != nil {
			showMessage("Inet VDI", err.Error(), windows.MB_ICONERROR)
			return
		}
		if running {
			if err := openManagePage(); err != nil {
				showMessage("Inet VDI", "เปิดหน้า Manage ไม่สำเร็จ: "+err.Error(), windows.MB_ICONERROR)
			}
			return
		}
		if !windows.GetCurrentProcessToken().IsElevated() {
			if err := elevate("install"); err != nil {
				showMessage("Inet VDI", err.Error(), windows.MB_ICONERROR)
			}
			return
		}
		cmd = "install"
	}
	switch cmd {
	case "run":
		startAll()
		fmt.Println("running (console). Ctrl+C to quit")
		select {}
	case "install":
		if !windows.GetCurrentProcessToken().IsElevated() {
			if err := elevate("install"); err != nil {
				showMessage("Inet VDI", err.Error(), windows.MB_ICONERROR)
			}
			return
		}
		if err := installService(); err != nil {
			showMessage("Inet VDI - ติดตั้งไม่สำเร็จ", err.Error(), windows.MB_ICONERROR)
			return
		}
		cfg, _ := LoadConfig()
		port := 8443
		if cfg != nil {
			port = cfg.Get().WebPort
		}
		showMessage("Inet VDI", fmt.Sprintf("ติดตั้งและเริ่ม Windows Service แล้ว\n\nหน้า Manage: https://127.0.0.1:%d/manage/\nหน้า Direct RDP: https://127.0.0.1:%d/rdp\n\nเปิดหน้า Manage เพื่อเริ่มตั้งค่าระบบ", port, port), windows.MB_ICONINFORMATION)
		if err := openManagePage(); err != nil {
			showMessage("Inet VDI", "Service เริ่มทำงานแล้ว แต่เปิดหน้า Manage ไม่สำเร็จ: "+err.Error(), windows.MB_ICONWARNING)
		}
	case "uninstall":
		if !windows.GetCurrentProcessToken().IsElevated() {
			if err := elevate("uninstall"); err != nil {
				showMessage("Inet VDI", err.Error(), windows.MB_ICONERROR)
			}
			return
		}
		m, err := mgr.Connect()
		if err != nil {
			showMessage("Inet VDI", err.Error(), windows.MB_ICONERROR)
			return
		}
		defer m.Disconnect()
		if err := removeService(m); err != nil {
			showMessage("Inet VDI - ถอนการติดตั้งไม่สำเร็จ", err.Error(), windows.MB_ICONERROR)
			return
		}
		showMessage("Inet VDI", "ถอนการติดตั้ง Windows Service แล้ว\nไฟล์ใน Program Files และ ProgramData ยังคงอยู่", windows.MB_ICONINFORMATION)
	default:
		fmt.Println("usage: webrdp-agent [run|install|uninstall]")
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
