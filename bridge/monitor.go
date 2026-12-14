package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Logger struct {
	mu    sync.Mutex
	lines []string
	file  io.Writer
	path  string
	echo  bool
}

func NewLogger(echo bool) *Logger {
	l := &Logger{path: filepath.Join(appDir(), "bridge.log"), echo: echo}
	if info, err := os.Stat(l.path); err == nil && info.Size() > 2<<20 {
		_ = os.Rename(l.path, l.path+".old")
	}
	if f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		l.file = f
	}
	return l
}

func (l *Logger) Printf(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05") + "  " + fmt.Sprintf(format, args...)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if len(l.lines) > 300 {
		l.lines = l.lines[len(l.lines)-300:]
	}
	if l.file != nil {
		fmt.Fprintln(l.file, line)
	}
	if l.echo {
		fmt.Println(line)
	}
}

func (l *Logger) Lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.lines))
	copy(out, l.lines)
	return out
}

type Monitor struct {
	bridge *Bridge
	mu     sync.Mutex
	status Status
	kick   chan struct{}
	notify func(Status)
}

func NewMonitor(b *Bridge) *Monitor {
	m := &Monitor{bridge: b, kick: make(chan struct{}, 1)}
	b.onChange = m.refreshLocal
	return m
}

func (m *Monitor) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Monitor) Run() {
	var lastState string
	for {
		cfg := m.bridge.store.Get()
		st := Status{}
		if !cfg.Ready() {
			st.State, st.Message = "setup", "Not set up yet — open the settings to pair with your streaming PC."
		} else {
			res, err := ping(cfg)
			st.StreamingPC = cfg.Host
			switch {
			case err != nil:
				st.State, st.Message = "error", err.Error()
			case !res.LumiaUp:
				st.State, st.Message = "warn", fmt.Sprintf("Connected to %s, but Lumia's Developer API is not answering there.", res.Name)
				st.StreamingPC = res.Name + " (" + cfg.Host + ")"
			default:
				st.State, st.Message = "ok", fmt.Sprintf("Connected to Lumia Stream on %s.", res.Name)
				st.StreamingPC = res.Name + " (" + cfg.Host + ")"
				st.LumiaUp = true
				st.LatencyMs = res.Latency
			}
		}
		m.mu.Lock()
		m.status.State, m.status.Message, m.status.StreamingPC = st.State, st.Message, st.StreamingPC
		m.status.LumiaUp, m.status.LatencyMs = st.LumiaUp, st.LatencyMs
		m.mu.Unlock()
		if st.State+st.Message != lastState {
			m.bridge.logger.Printf("Status: %s", st.Message)
			lastState = st.State + st.Message
		}
		m.refreshLocal()

		select {
		case <-m.kick:
		case <-time.After(10 * time.Second):
		}
	}
}

func (m *Monitor) refreshLocal() {
	httpOK, httpsOK, bindErr := m.bridge.listenerState()
	m.mu.Lock()
	m.status.HTTPListening = httpOK
	m.status.HTTPSListening = httpsOK
	m.status.BindError = bindErr
	m.status.Active = m.bridge.activeConns.Load()
	m.status.Total = m.bridge.totalConns.Load()
	m.status.Alerts = m.bridge.alertsSent.Load()
	m.status.LastActivity = m.bridge.lastActivity.Load()
	st := m.effective()
	m.mu.Unlock()
	if m.notify != nil {
		m.notify(st)
	}
}

func (m *Monitor) effective() Status {
	st := m.status
	if st.BindError != "" {
		st.State = "error"
		st.Message = "Games can't connect: " + st.BindError
	}
	return st
}

func (m *Monitor) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.effective()
}
