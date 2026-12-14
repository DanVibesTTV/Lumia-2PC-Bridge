package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type Listener struct {
	Name   string
	Target string
	Port   func(Config) int
	Active func(Config) bool

	mu        sync.Mutex
	listeners []net.Listener
	bound     int
	bindErr   string
}

type Bridge struct {
	store  *ConfigStore
	logger *Logger
	http   *Listener
	https  *Listener

	activeConns  atomic.Int64
	totalConns   atomic.Int64
	alertsSent   atomic.Int64
	lastActivity atomic.Int64

	onChange func()
}

func NewBridge(store *ConfigStore, logger *Logger) *Bridge {
	b := &Bridge{store: store, logger: logger}
	b.http = &Listener{
		Name: "HTTP/WebSocket", Target: "http",
		Port:   func(c Config) int { return c.LocalHTTPPort },
		Active: func(Config) bool { return true },
	}
	b.https = &Listener{
		Name: "HTTPS/WSS", Target: "https",
		Port:   func(c Config) int { return c.LocalHTTPSPort },
		Active: func(c Config) bool { return c.ForwardHTTPS },
	}
	return b
}

func (b *Bridge) Start() {
	go b.keepBound(b.http)
	go b.keepBound(b.https)
}

func (b *Bridge) Rebind() {
	b.closeListener(b.http)
	b.closeListener(b.https)
}

func (b *Bridge) closeListener(l *Listener) {
	l.mu.Lock()
	for _, ln := range l.listeners {
		ln.Close()
	}
	l.listeners = nil
	l.bound = 0
	l.mu.Unlock()
}

// keepBound retries binding forever so the bridge recovers when a local Lumia install releases the port.
func (b *Bridge) keepBound(l *Listener) {
	for {
		cfg := b.store.Get()
		l.mu.Lock()
		needBind := l.listeners == nil && l.Active(cfg)
		l.mu.Unlock()
		if needBind {
			b.bind(l, cfg)
		}
		time.Sleep(2 * time.Second)
	}
}

func (b *Bridge) bind(l *Listener, cfg Config) {
	port := l.Port(cfg)
	var lns []net.Listener
	var firstErr error
	for _, host := range []string{"127.0.0.1", "::1"} {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			if host == "127.0.0.1" {
				firstErr = err
			}
			continue
		}
		lns = append(lns, ln)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if firstErr != nil {
		for _, ln := range lns {
			ln.Close()
		}
		msg := fmt.Sprintf("port %d is in use — is Lumia Stream (or another app) running on this PC?", port)
		if l.bindErr != msg {
			b.logger.Printf("ERROR %s listener: %s", l.Name, msg)
			l.bindErr = msg
			b.changed()
		}
		return
	}
	l.listeners = lns
	l.bound = port
	if l.bindErr != "" {
		l.bindErr = ""
	}
	b.logger.Printf("Listening for games on localhost:%d (%s)", port, l.Name)
	b.changed()
	for _, ln := range lns {
		go b.acceptLoop(l, ln)
	}
}

func (b *Bridge) acceptLoop(l *Listener, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go b.handle(l, conn)
	}
}

func (b *Bridge) changed() {
	if b.onChange != nil {
		go b.onChange()
	}
}

func (b *Bridge) handle(l *Listener, client net.Conn) {
	defer client.Close()
	cfg := b.store.Get()
	if !cfg.Ready() {
		b.logger.Printf("A game tried to connect, but the bridge is not set up yet (open the settings).")
		if l.Target == "http" {
			writeHTTPError(client, "2-PC Bridge is not set up yet. Open its settings on the gaming PC.")
		}
		return
	}
	remote, reader, err := openTunnel(cfg, l.Target)
	if err != nil {
		b.logger.Printf("ERROR forwarding a game connection: %v", err)
		if l.Target == "http" {
			writeHTTPError(client, "2-PC Bridge: "+err.Error())
		}
		return
	}
	defer remote.Close()

	b.activeConns.Add(1)
	b.totalConns.Add(1)
	b.lastActivity.Store(time.Now().Unix())
	b.changed()
	defer func() {
		b.activeConns.Add(-1)
		b.changed()
	}()

	upstreamDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(client, reader)
		if tcp, ok := client.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		close(upstreamDone)
	}()

	var src io.Reader = client
	if l.Target == "http" {
		src = &sniffer{r: client, onRequest: b.onRequest}
	}
	_, _ = io.Copy(remote, src)
	if tcp, ok := remote.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}
	select {
	case <-upstreamDone:
	case <-time.After(30 * time.Second):
	}
}

var tokenRe = regexp.MustCompile(`(?i)(token=)[^&\s]+`)

func (b *Bridge) onRequest(method, path string) {
	b.lastActivity.Store(time.Now().Unix())
	clean := tokenRe.ReplaceAllString(path, "${1}***")
	if method == "POST" && bytes.HasPrefix([]byte(path), []byte("/api/send")) {
		b.alertsSent.Add(1)
		b.changed()
	}
	b.logger.Printf("Game → Lumia: %s %s", method, clean)
}

func writeHTTPError(w io.Writer, msg string) {
	body := msg + "\n"
	fmt.Fprintf(w, "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
}

var requestLineRe = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE|OPTIONS|HEAD) (/\S*) HTTP/1\.[01]\r?$`)

// sniffer reports HTTP request lines that start a read chunk, for the activity log only.
// WebSocket frames after an upgrade never match the pattern, so they pass through silently.
type sniffer struct {
	r         io.Reader
	onRequest func(method, path string)
	upgraded  bool
}

func (s *sniffer) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 && !s.upgraded {
		chunk := p[:n]
		sc := bufio.NewScanner(bytes.NewReader(chunk))
		if sc.Scan() {
			if m := requestLineRe.FindSubmatch(sc.Bytes()); m != nil {
				s.onRequest(string(m[1]), string(m[2]))
			}
		}
		if bytes.Contains(bytes.ToLower(chunk), []byte("upgrade: websocket")) {
			s.upgraded = true
		}
	}
	return n, err
}

type Status struct {
	State          string `json:"state"`
	Message        string `json:"message"`
	StreamingPC    string `json:"streamingPc"`
	LumiaUp        bool   `json:"lumiaUp"`
	LatencyMs      int64  `json:"latencyMs"`
	HTTPListening  bool   `json:"httpListening"`
	HTTPSListening bool   `json:"httpsListening"`
	BindError      string `json:"bindError"`
	Active         int64  `json:"activeConnections"`
	Total          int64  `json:"totalConnections"`
	Alerts         int64  `json:"alertsSent"`
	LastActivity   int64  `json:"lastActivity"`
}

func (b *Bridge) listenerState() (httpOK, httpsOK bool, bindErr string) {
	b.http.mu.Lock()
	httpOK = b.http.listeners != nil
	bindErr = b.http.bindErr
	b.http.mu.Unlock()
	b.https.mu.Lock()
	httpsOK = b.https.listeners != nil
	if bindErr == "" {
		bindErr = b.https.bindErr
	}
	b.https.mu.Unlock()
	return
}
