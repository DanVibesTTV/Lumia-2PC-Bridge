package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	protocolVersion = "LUMIABRIDGE/1"
	discoverRequest = "LUMIABRIDGE_DISCOVER/1"
	discoveryPort   = 39251
	dialTimeout     = 3 * time.Second
	replyTimeout    = 5 * time.Second
)

type HandshakeError struct{ Code string }

func (e *HandshakeError) Error() string { return describeCode(e.Code) }

func describeCode(code string) string {
	switch code {
	case "bad_key":
		return "the pairing key does not match the one in the Lumia plugin"
	case "not_allowed":
		return "this PC is not in the plugin's Allowed Gaming PCs list"
	case "blocked":
		return "temporarily blocked after too many wrong pairing keys (wait a minute)"
	case "lumia_unreachable":
		return "the plugin could not reach Lumia's API on the streaming PC (is the Developer API enabled?)"
	case "bad_target":
		return "the 2-PC Bridge plugin on the streaming PC is too old for extra ports — update it to 1.1 or newer"
	case "port_not_allowed":
		return "this port is not in the plugin's \"Extra Ports Games May Reach\" list on the streaming PC"
	case "port_unreachable":
		return "nothing is answering on that port on the streaming PC (is the program or plugin that uses it running?)"
	case "timeout":
		return "the plugin timed out waiting for the handshake"
	default:
		return "the plugin refused the connection (" + code + ")"
	}
}

func companionAddr(c Config) string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// openTunnel connects to the companion plugin and completes the handshake.
// On success the returned connection is a raw pipe to Lumia's API on the streaming PC.
func openTunnel(c Config, target string) (net.Conn, *bufio.Reader, error) {
	conn, err := net.DialTimeout("tcp", companionAddr(c), dialTimeout)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot reach the streaming PC at %s: %w", companionAddr(c), err)
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetKeepAlivePeriod(30 * time.Second)
	}
	key := strings.ReplaceAll(strings.TrimSpace(c.Key), " ", "")
	_ = conn.SetDeadline(time.Now().Add(replyTimeout))
	if _, err := fmt.Fprintf(conn, "%s %s %s\n", protocolVersion, key, target); err != nil {
		conn.Close()
		return nil, nil, err
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("no answer from the bridge plugin on %s (is the 2-PC Bridge plugin enabled in Lumia?)", companionAddr(c))
	}
	_ = conn.SetDeadline(time.Time{})
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "ERR ") {
		conn.Close()
		return nil, nil, &HandshakeError{Code: strings.TrimPrefix(line, "ERR ")}
	}
	if !strings.HasPrefix(line, "OK") {
		conn.Close()
		return nil, nil, errors.New("unexpected answer from the streaming PC: " + line)
	}
	if target == "ping" {
		return conn, bufio.NewReader(strings.NewReader(line)), nil
	}
	return conn, reader, nil
}

type PingResult struct {
	LumiaUp bool   `json:"lumiaUp"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Latency int64  `json:"latencyMs"`
	// Extra holds the plugin's extra ports and whether each answers; nil for 1.0 plugins.
	Extra map[int]bool `json:"extra"`
}

func ping(c Config) (PingResult, error) {
	start := time.Now()
	conn, reader, err := openTunnel(c, "ping")
	if err != nil {
		return PingResult{}, err
	}
	conn.Close()
	line, _ := reader.ReadString('\n')
	res := PingResult{Latency: time.Since(start).Milliseconds()}
	for _, field := range strings.Fields(line) {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		v, _ = url.QueryUnescape(v)
		switch k {
		case "lumia":
			res.LumiaUp = v == "up"
		case "name":
			res.Name = v
		case "version":
			res.Version = v
		case "extra":
			res.Extra = map[int]bool{}
			for _, item := range strings.Split(v, ",") {
				ps, state, ok := strings.Cut(item, ":")
				if p, err := strconv.Atoi(ps); ok && err == nil {
					res.Extra[p] = state == "up"
				}
			}
		}
	}
	return res, nil
}

type Discovered struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Version string `json:"version"`
}

func broadcastAddrs() []string {
	addrs := map[string]bool{"255.255.255.255": true}
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		list, _ := iface.Addrs()
		for _, a := range list {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || len(ipnet.Mask) != 4 {
				continue
			}
			b := make(net.IP, 4)
			for i := range ip4 {
				b[i] = ip4[i] | ^ipnet.Mask[i]
			}
			addrs[b.String()] = true
		}
	}
	out := make([]string, 0, len(addrs))
	for a := range addrs {
		out = append(out, a)
	}
	return out
}

func discover(wait time.Duration) ([]Discovered, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	for _, b := range broadcastAddrs() {
		_, _ = conn.WriteToUDP([]byte(discoverRequest), &net.UDPAddr{IP: net.ParseIP(b), Port: discoveryPort})
	}
	found := map[string]Discovered{}
	buf := make([]byte, 2048)
	deadline := time.Now().Add(wait)
	for {
		_ = conn.SetReadDeadline(deadline)
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			break
		}
		var reply struct {
			LumiaBridge int    `json:"lumiaBridge"`
			Name        string `json:"name"`
			Port        int    `json:"port"`
			Version     string `json:"version"`
		}
		if json.Unmarshal(buf[:n], &reply) != nil || reply.LumiaBridge != 1 {
			continue
		}
		host := from.IP.String()
		found[host] = Discovered{Name: reply.Name, Host: host, Port: reply.Port, Version: reply.Version}
	}
	out := make([]Discovered, 0, len(found))
	for _, d := range found {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out, nil
}
