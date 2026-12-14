package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type route struct {
	Port   int
	Target string
}

func (r route) label() string {
	switch r.Target {
	case "http":
		return "Lumia API"
	case "https":
		return "Lumia HTTPS API"
	}
	if r.Port == 39250 {
		return "Stream Board Games plugin"
	}
	return "extra port"
}

func desiredRoutes(c Config) map[int]route {
	out := map[int]route{c.LocalHTTPPort: {c.LocalHTTPPort, "http"}}
	if c.ForwardHTTPS {
		out[c.LocalHTTPSPort] = route{c.LocalHTTPSPort, "https"}
	}
	for _, p := range c.ExtraPorts {
		if _, taken := out[p]; !taken {
			out[p] = route{p, "port:" + strconv.Itoa(p)}
		}
	}
	return out
}

type portListener struct {
	route     route
	listeners []net.Listener
}

type Bridge struct {
	store  *ConfigStore
	logger *Logger

	mu       sync.Mutex
	bound    map[int]*portListener
	bindErrs map[int]string
	owners   map[int]*PortOwner

	activeConns  atomic.Int64
	totalConns   atomic.Int64
	alertsSent   atomic.Int64
	lastActivity atomic.Int64

	onChange func()
	kick     chan struct{}
}

func NewBridge(store *ConfigStore, logger *Logger) *Bridge {
	return &Bridge{
		store:    store,
		logger:   logger,
		bound:    map[int]*portListener{},
		bindErrs: map[int]string{},
		owners:   map[int]*PortOwner{},
		kick:     make(chan struct{}, 1),
	}
}

func (b *Bridge) Start() { go b.manage() }

// Rebind applies changed ports right away instead of waiting for the next retry tick.
func (b *Bridge) Rebind() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// manage keeps the bound ports in line with the settings and retries ports that are busy,
// so the bridge recovers by itself when a local Lumia install releases its port.
func (b *Bridge) manage() {
	for {
		want := desiredRoutes(b.store.Get())
		b.mu.Lock()
		for port, pl := range b.bound {
			if r, ok := want[port]; !ok || r != pl.route {
				for _, ln := range pl.listeners {
					ln.Close()
				}
				delete(b.bound, port)
				b.logger.Printf("Stopped listening on localhost:%d", port)
			}
		}
		for port := range b.bindErrs {
			if _, ok := want[port]; !ok {
				delete(b.bindErrs, port)
				delete(b.owners, port)
			}
		}
		var missing []route
		for port, r := range want {
			if _, ok := b.bound[port]; !ok {
				missing = append(missing, r)
			}
		}
		b.mu.Unlock()
		sort.Slice(missing, func(i, j int) bool { return missing[i].Port < missing[j].Port })
		for _, r := range missing {
			b.bind(r)
		}
		b.changed()
		select {
		case <-b.kick:
		case <-time.After(2 * time.Second):
		}
	}
}

func (b *Bridge) bind(r route) {
	var lns []net.Listener
	var firstErr error
	for _, host := range []string{"127.0.0.1", "::1"} {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(r.Port)))
		if err != nil {
			if host == "127.0.0.1" {
				firstErr = err
			}
			continue
		}
		lns = append(lns, ln)
	}
	var owner *PortOwner
	if firstErr != nil {
		for _, ln := range lns {
			ln.Close()
		}
		owner = findPortOwner(r.Port)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if firstErr != nil {
		msg := busyMessage(r, owner, firstErr)
		b.owners[r.Port] = owner
		if b.bindErrs[r.Port] != msg {
			b.logger.Printf("ERROR %s", msg)
			if owner != nil && owner.Path != "" {
				b.logger.Printf("      program: %s", owner.Path)
			}
			b.bindErrs[r.Port] = msg
		}
		return
	}
	delete(b.bindErrs, r.Port)
	delete(b.owners, r.Port)
	pl := &portListener{route: r, listeners: lns}
	b.bound[r.Port] = pl
	b.logger.Printf("Listening for games on localhost:%d (%s)", r.Port, r.label())
	for _, ln := range lns {
		go b.acceptLoop(r, ln)
	}
}

func busyMessage(r route, owner *PortOwner, err error) string {
	if owner != nil {
		hint := "Close it on this PC"
		switch {
		case strings.HasPrefix(owner.Name, "Lumia Stream"):
			hint = "Close Lumia Stream on this PC — in a 2-PC setup it runs on the streaming PC only"
		case strings.HasPrefix(owner.Name, "another copy"):
			hint = "Quit the other copy from its tray icon"
		case hasService(owner.Services, "iphlpsvc"):
			hint = fmt.Sprintf("Remove the forward in an admin Command Prompt: netsh interface portproxy delete v4tov4 listenaddress=127.0.0.1 listenport=%d (list all with: netsh interface portproxy show all)", r.Port)
		case owner.PID == 4:
			hint = "Pick another port, or remove the reservation (netsh http show urlacl)"
		}
		return fmt.Sprintf("port %d (%s) is used by %s. %s.", r.Port, r.label(), owner.Short(), hint)
	}
	if isAccessDenied(err) {
		return fmt.Sprintf("port %d (%s) can't be used: %s.", r.Port, r.label(), reservedPortHelp)
	}
	return fmt.Sprintf("port %d (%s) is in use by another program on this PC.", r.Port, r.label())
}

func (b *Bridge) acceptLoop(r route, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go b.handle(r, conn)
	}
}

func (b *Bridge) changed() {
	if b.onChange != nil {
		go b.onChange()
	}
}

func (b *Bridge) handle(r route, client net.Conn) {
	defer client.Close()
	plainHTTP := r.Target != "https"
	cfg := b.store.Get()
	if !cfg.Ready() {
		b.logger.Printf("A game tried to connect on port %d, but the bridge is not set up yet (open the settings).", r.Port)
		if plainHTTP {
			writeHTTPError(client, "2-PC Bridge is not set up yet. Open its settings on the gaming PC.")
		}
		return
	}
	remote, reader, err := openTunnel(cfg, r.Target)
	if err != nil {
		b.logger.Printf("ERROR forwarding a game connection on port %d (%s): %v", r.Port, r.label(), err)
		if plainHTTP {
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
	if plainHTTP {
		port := r.Port
		src = &sniffer{r: client, onRequest: func(m, p string) { b.onRequest(port, m, p) }}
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

func (b *Bridge) onRequest(port int, method, path string) {
	b.lastActivity.Store(time.Now().Unix())
	clean := tokenRe.ReplaceAllString(path, "${1}***")
	if method == "POST" && (strings.HasPrefix(path, "/api/send") || strings.HasPrefix(path, "/alert")) {
		b.alertsSent.Add(1)
		b.changed()
	}
	b.logger.Printf("Game → streaming PC :%d  %s %s", port, method, clean)
}

func writeHTTPError(w io.Writer, msg string) {
	body := msg + "\n"
	fmt.Fprintf(w, "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nAccess-Control-Allow-Origin: *\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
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

type PortState struct {
	Port      int        `json:"port"`
	Label     string     `json:"label"`
	Listening bool       `json:"listening"`
	Remote    string     `json:"remote"`
	Error     string     `json:"error"`
	Owner     *PortOwner `json:"owner,omitempty"`
}

type Status struct {
	State        string      `json:"state"`
	Message      string      `json:"message"`
	StreamingPC  string      `json:"streamingPc"`
	LumiaUp      bool        `json:"lumiaUp"`
	LatencyMs    int64       `json:"latencyMs"`
	Ports        []PortState `json:"ports"`
	BindError    string      `json:"bindError"`
	Active       int64       `json:"activeConnections"`
	Total        int64       `json:"totalConnections"`
	Alerts       int64       `json:"alertsSent"`
	LastActivity int64       `json:"lastActivity"`
}

// portStates lists every wanted port; remote holds the plugin's view from the last ping
// ("up", "down", "not allowed" or "" when unknown).
func (b *Bridge) portStates(remote map[int]string) ([]PortState, string) {
	want := desiredRoutes(b.store.Get())
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]PortState, 0, len(want))
	firstErr := ""
	for port, r := range want {
		_, ok := b.bound[port]
		ps := PortState{Port: port, Label: r.label(), Listening: ok, Error: b.bindErrs[port], Owner: b.owners[port]}
		if strings.HasPrefix(r.Target, "port:") {
			ps.Remote = remote[port]
		}
		out = append(out, ps)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	for _, ps := range out {
		if ps.Error != "" {
			firstErr = ps.Error
			break
		}
	}
	return out, firstErr
}
