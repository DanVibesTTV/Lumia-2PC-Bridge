package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

const uiPort = 39259

type UI struct {
	store   *ConfigStore
	bridge  *Bridge
	monitor *Monitor
	logger  *Logger
	token   string
	addr    string
}

func NewUI(store *ConfigStore, b *Bridge, m *Monitor, l *Logger) *UI {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return &UI{store: store, bridge: b, monitor: m, logger: l, token: hex.EncodeToString(buf)}
}

func (u *UI) URL() string {
	return "http://" + u.addr + "/?t=" + u.token
}

func (u *UI) Listen() (net.Listener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(uiPort))
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
	}
	u.addr = ln.Addr().String()
	return ln, nil
}

func (u *UI) Serve(ln net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", u.index)
	mux.HandleFunc("/api/config", u.guard(u.config))
	mux.HandleFunc("/api/status", u.guard(u.status))
	mux.HandleFunc("/api/discover", u.guard(u.discover))
	mux.HandleFunc("/api/test", u.guard(u.test))
	mux.HandleFunc("/api/log", u.guard(u.log))
	mux.HandleFunc("/api/autostart", u.guard(u.autostart))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return srv.Serve(ln)
}

// guard blocks other websites from driving this local UI (DNS rebinding and CSRF).
func (u *UI) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, port, _ := net.SplitHostPort(u.addr)
		if r.Host != u.addr && r.Host != "localhost:"+port {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Header.Get("X-Bridge-Token") != u.token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

func (u *UI) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" || r.URL.Query().Get("t") != u.token {
		http.Error(w, "Open the settings from the 2-PC Bridge tray icon.", http.StatusForbidden)
		return
	}
	page, _ := webFS.ReadFile("web/index.html")
	html := strings.Replace(string(page), "__TOKEN__", u.token, 1)
	html = strings.Replace(html, "__VERSION__", appVersion, 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'")
	_, _ = w.Write([]byte(html))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (u *UI) config(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, u.store.Get())
	case http.MethodPost:
		var c Config
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&c); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		old := u.store.Get()
		if err := u.store.Set(c); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		nc := u.store.Get()
		u.logger.Printf("Settings saved (streaming PC %s:%d).", nc.Host, nc.Port)
		if old.LocalHTTPPort != nc.LocalHTTPPort || old.LocalHTTPSPort != nc.LocalHTTPSPort || old.ForwardHTTPS != nc.ForwardHTTPS {
			u.bridge.Rebind()
		}
		u.monitor.Kick()
		writeJSON(w, nc)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (u *UI) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, u.monitor.Status())
}

func (u *UI) discover(w http.ResponseWriter, r *http.Request) {
	found, err := discover(1500 * time.Millisecond)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, found)
}

func (u *UI) test(w http.ResponseWriter, r *http.Request) {
	var c Config
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&c); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c = sanitize(c)
	res, err := ping(c)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	if !res.LumiaUp {
		writeJSON(w, map[string]any{"ok": false, "message": "Paired with " + res.Name + ", but Lumia's Developer API is not answering on that PC. Turn it on in Lumia → Settings → Developer API."})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "message": "Paired with " + res.Name + " — Lumia is answering (" + strconv.FormatInt(res.Latency, 10) + " ms)."})
}

func (u *UI) log(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, u.logger.Lines())
}

func (u *UI) autostart(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct{ Enabled bool }
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body)
		if err := setAutostart(body.Enabled); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, map[string]bool{"supported": autostartSupported, "enabled": autostartEnabled()})
}
