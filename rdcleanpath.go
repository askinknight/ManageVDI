package main

import (
	"crypto/tls"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

// RDCleanPath proxy (protocol used by the IronRDP web client).
// PDU layout taken from the ironrdp-rdcleanpath crate (v0.2.1): DER SEQUENCE,
// every field EXPLICIT context-specific [n]; version = 3389+1.
const rdcpVersion = 3390

type rdcpErr struct {
	Code int `asn1:"explicit,tag:0"`
	HTTP int `asn1:"explicit,tag:1,optional"`
	WSA  int `asn1:"explicit,tag:2,optional"`
	TLS  int `asn1:"explicit,tag:3,optional"`
}

type rdcpPDU struct {
	Version     int64    `asn1:"explicit,tag:0"`
	Error       rdcpErr  `asn1:"explicit,tag:1,optional"`
	Destination string   `asn1:"explicit,tag:2,optional,utf8"`
	ProxyAuth   string   `asn1:"explicit,tag:3,optional,utf8"`
	ServerAuth  string   `asn1:"explicit,tag:4,optional,utf8"`
	PCB         string   `asn1:"explicit,tag:5,optional,utf8"`
	X224        []byte   `asn1:"explicit,tag:6,optional"`
	CertChain   [][]byte `asn1:"explicit,tag:7,optional"`
	ServerAddr  string   `asn1:"explicit,tag:9,optional,utf8"`
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  64 * 1024,
	WriteBufferSize: 64 * 1024,
	CheckOrigin: func(r *http.Request) bool {
		o := r.Header.Get("Origin")
		if o == "" {
			return true
		}
		u, err := url.Parse(o)
		return err == nil && u.Host == r.Host
	},
}

func sendPDU(ws *websocket.Conn, p rdcpPDU) {
	if err := sendPDUChecked(ws, p); err != nil {
		log.Printf("rdcleanpath: send response PDU: %v", err)
	}
}

// sendErr sends an RDCleanPath error PDU with the given HTTP status code.
func sendErr(ws *websocket.Conn, status int) {
	sendPDU(ws, rdcpPDU{Version: rdcpVersion, Error: rdcpErr{Code: 1, HTTP: status}})
}

// sendErrWithOS sends an RDCleanPath error PDU including the underlying OS
// error (e.g. a Windows WSA error code) when one can be extracted, so the
// client can show a more useful diagnostic than just "general error".
func sendErrWithOS(ws *websocket.Conn, status int, err error) {
	e := rdcpErr{Code: 1, HTTP: status}
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) {
			if se, ok := opErr.Err.(*os.SyscallError); ok {
				if errno, ok := se.Err.(syscall.Errno); ok {
					e.WSA = int(errno)
				}
			} else if errno, ok := opErr.Err.(syscall.Errno); ok {
				e.WSA = int(errno)
			}
		}
	}
	sendPDU(ws, rdcpPDU{Version: rdcpVersion, Error: e})
}

func readTPKT(c net.Conn) ([]byte, error) {
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	defer c.SetReadDeadline(time.Time{})
	h := make([]byte, 4)
	if _, err := io.ReadFull(c, h); err != nil {
		return nil, err
	}
	if h[0] != 3 {
		return nil, errors.New("not a TPKT packet")
	}
	n := int(binary.BigEndian.Uint16(h[2:4]))
	if n < 4 {
		return nil, errors.New("bad TPKT length")
	}
	b := make([]byte, n)
	copy(b, h)
	if _, err := io.ReadFull(c, b[4:]); err != nil {
		return nil, err
	}
	return b, nil
}

// X.224 Connection Confirm: TPKT(4) + X.224 CC header(7) then optional RDP_NEG_RSP(2)/FAILURE(3).
func negInfo(p []byte) (typ byte, val uint32) {
	if len(p) >= 19 && (p[11] == 2 || p[11] == 3) {
		return p[11], binary.LittleEndian.Uint32(p[15:19])
	}
	return 0, 0
}

func (g *Gateway) rdcleanpath(w http.ResponseWriter, r *http.Request) {
	if !g.cfg.Get().WebEnabled {
		http.Error(w, "Web RDP is disabled by the administrator", http.StatusServiceUnavailable)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("rdcleanpath: websocket upgrade from %s (origin %q, host %q): %v",
			r.RemoteAddr, r.Header.Get("Origin"), r.Host, err)
		return
	}
	defer ws.Close()
	log.Printf("rdcleanpath: websocket connected from %s", r.RemoteAddr)
	ws.SetReadLimit(1 << 20)
	ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	messageType, msg, err := ws.ReadMessage()
	if err != nil {
		log.Printf("rdcleanpath: initial PDU read from %s: %v", r.RemoteAddr, err)
		return
	}
	if messageType != websocket.BinaryMessage {
		log.Printf("rdcleanpath: initial PDU from %s used websocket message type %d", r.RemoteAddr, messageType)
		sendErr(ws, 400)
		return
	}
	var req rdcpPDU
	if rest, err := asn1.Unmarshal(msg, &req); err != nil || len(rest) != 0 || req.Version != rdcpVersion || len(req.X224) == 0 {
		log.Printf("rdcleanpath: bad request from %s: decode=%v trailing=%d version=%d x224=%d",
			r.RemoteAddr, err, len(rest), req.Version, len(req.X224))
		sendErr(ws, 400)
		return
	}
	if !g.Tokens.Valid(req.ProxyAuth) {
		log.Printf("rdcleanpath: invalid or expired connect token from %s", r.RemoteAddr)
		sendErr(ws, 401)
		return
	}

	// Honor the RDP destination requested by the client/session so a proxied
	// private node reaches its own RDP server. Fall back to this machine's
	// configured RDP target when no destination is provided (single-machine mode).
	target := req.Destination
	if target == "" {
		target = g.cfg.Get().RDPTarget
	}
	target = normalizeRDPTarget(target)
	log.Printf("rdcleanpath: dialing RDP target %s (requested: %s)", target, req.Destination)
	tc, err := net.DialTimeout("tcp", target, 10*time.Second)
	if err != nil {
		log.Printf("rdcleanpath: dial %s: %v", target, err)
		sendErrWithOS(ws, 502, err)
		return
	}
	defer tc.Close()

	sess, ok := g.addSession(r.RemoteAddr, func() { ws.Close(); tc.Close() })
	if !ok {
		log.Printf("rdcleanpath: session limit reached for %s", r.RemoteAddr)
		sendErr(ws, 429)
		return
	}
	defer g.delSession(sess.ID)

	if _, err := tc.Write(req.X224); err != nil {
		log.Printf("rdcleanpath: write X.224 request to %s: %v", target, err)
		sendErr(ws, 502)
		return
	}
	cc, err := readTPKT(tc)
	if err != nil {
		log.Println("rdcleanpath: x224 confirm:", err)
		sendErr(ws, 502)
		return
	}
	typ, val := negInfo(cc)
	if typ == 3 {
		log.Printf("rdcleanpath: RDP target %s rejected negotiation (failure code %d)", target, val)
		sendPDU(ws, rdcpPDU{Version: rdcpVersion, Error: rdcpErr{Code: 2}, X224: cc})
		return
	}
	if typ != 2 || val&(1|2|8) == 0 { // need TLS / CredSSP / CredSSP+early-auth
		log.Println("rdcleanpath: server did not select TLS/CredSSP")
		sendErr(ws, 502)
		return
	}

	tc.SetDeadline(time.Now().Add(10 * time.Second))
	tlsConn := tls.Client(tc, &tls.Config{
		InsecureSkipVerify: true, // local RDP server certificates are commonly self-signed.
		MinVersion:         tls.VersionTLS12,
		MaxVersion:         tls.VersionTLS12,
	})
	if err := tlsConn.Handshake(); err != nil {
		log.Println("rdcleanpath: tls:", err)
		sendErr(ws, 502)
		return
	}
	tc.SetDeadline(time.Time{})
	state := tlsConn.ConnectionState()
	log.Printf("rdcleanpath: RDP security protocol 0x%08x; TLS version %s cipher 0x%04x",
		val, tls.VersionName(state.Version), state.CipherSuite)

	var chain [][]byte
	for _, c := range state.PeerCertificates {
		chain = append(chain, c.Raw)
	}
	host, _, _ := net.SplitHostPort(tc.RemoteAddr().String())
	if len(chain) == 0 {
		log.Printf("rdcleanpath: RDP target %s TLS handshake returned no peer certificate", target)
		sendErr(ws, 502)
		return
	}
	if err := sendPDUChecked(ws, rdcpPDU{Version: rdcpVersion, X224: cc, CertChain: chain, ServerAddr: host}); err != nil {
		log.Printf("rdcleanpath: send connection response to %s: %v", r.RemoteAddr, err)
		return
	}
	log.Printf("rdcleanpath: session %s from %s established", sess.ID, r.RemoteAddr)

	// Plain bridging from here: browser (binary WS messages) <-> TLS stream.
	ws.SetReadDeadline(time.Time{})
	done := make(chan struct{}, 2)
	go func() {
		for {
			_, b, err := ws.ReadMessage()
			if err != nil {
				if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					log.Printf("rdcleanpath: browser websocket read for session %s: %v", sess.ID, err)
				}
				break
			}
			if _, err := tlsConn.Write(b); err != nil {
				log.Printf("rdcleanpath: write browser data to RDP for session %s: %v", sess.ID, err)
				break
			}
		}
		done <- struct{}{}
	}()
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := tlsConn.Read(buf)
			if n > 0 {
				if err := ws.WriteMessage(websocket.BinaryMessage, buf[:n]); err != nil {
					log.Printf("rdcleanpath: write RDP data to browser for session %s: %v", sess.ID, err)
					break
				}
			}
			if err != nil {
				if !errors.Is(err, net.ErrClosed) {
					log.Printf("rdcleanpath: RDP TLS read for session %s: %v", sess.ID, err)
				}
				break
			}
		}
		done <- struct{}{}
	}()
	<-done
	log.Printf("rdcleanpath: session %s closed", sess.ID)
}

func sendPDUChecked(ws *websocket.Conn, p rdcpPDU) error {
	b, err := asn1.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode RDCleanPath PDU: %w", err)
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		return fmt.Errorf("write RDCleanPath PDU: %w", err)
	}
	return nil
}

// normalizeRDPTarget rewrites a destination that points back at this gateway
// machine (for example a public domain that resolves to this server's own IP)
// to the loopback address. That prevents the RDP proxy from trying to hairpin
// through the public interface when the RDP server is running locally on the
// same machine as the gateway (e.g. the server only exposes port 443).
func normalizeRDPTarget(target string) string {
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return target
	}

	// Collect the local machine's non-loopback IPv4 addresses.
	var localIPs []net.IP
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				var ip net.IP
				switch v := addr.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				if ip != nil && !ip.IsLoopback() && ip.To4() != nil {
					localIPs = append(localIPs, ip)
				}
			}
		}
	}

	// If the requested host is a local IP, rewrite to loopback.
	if reqIP := net.ParseIP(host); reqIP != nil {
		for _, lip := range localIPs {
			if lip.Equal(reqIP) {
				return "127.0.0.1:" + port
			}
		}
	}

	// If the requested hostname resolves to a local IP, rewrite to loopback.
	if ips, err := net.LookupHost(host); err == nil {
		for _, ipStr := range ips {
			ip := net.ParseIP(ipStr)
			if ip != nil {
				if ip.IsLoopback() {
					return "127.0.0.1:" + port
				}
				for _, lip := range localIPs {
					if lip.Equal(ip) {
						return "127.0.0.1:" + port
					}
				}
			}
		}
	}

	return target
}
