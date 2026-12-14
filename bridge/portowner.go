package main

import (
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
)

// PortOwner is the program that already listens on a port the bridge wants.
type PortOwner struct {
	PID  int    `json:"pid"`
	Exe  string `json:"exe"`
	Path string `json:"path"`
	Name string `json:"name"`
	// Services lists the Windows services running in this process (for svchost.exe).
	Services []string `json:"services,omitempty"`
}

var knownPrograms = map[string]string{
	"lumia stream.exe":     "Lumia Stream",
	"lumiastream.exe":      "Lumia Stream",
	"lumiabridge.exe":      "another copy of the 2-PC Bridge app",
	"streamer.bot.exe":     "Streamer.bot",
	"streamboardgames.exe": "Stream Board Games",
	"obs64.exe":            "OBS Studio",
	"node.exe":             "a Node.js program",
	"python.exe":           "a Python program",
	"javaw.exe":            "a Java program",
	"java.exe":             "a Java program",
}

// describeOwner names a process from its full path, or from just its exe name when Windows
// won't give the path without admin rights, plus any services it hosts.
func describeOwner(pid int, path, exe string, services []string) *PortOwner {
	if path != "" {
		// Split on both separators so Windows paths read the same in tests on other systems.
		exe = path[strings.LastIndexAny(path, `\/`)+1:]
	}
	o := &PortOwner{PID: pid, Path: path, Exe: exe, Services: services}
	switch {
	case hasService(services, "iphlpsvc"):
		o.Name = "the Windows IP Helper service (a netsh port forward)"
	case len(services) > 0:
		o.Name = "the Windows service " + strings.Join(services, ", ")
	case pid == 4:
		o.Name = "Windows (System — a service reserved this port through HTTP.sys)"
	case o.Exe == "":
		o.Name = fmt.Sprintf("a program Windows won't name without admin rights (PID %d)", pid)
	default:
		if n, ok := knownPrograms[strings.ToLower(o.Exe)]; ok {
			o.Name = n
		} else {
			o.Name = strings.TrimSuffix(o.Exe, filepath.Ext(o.Exe))
		}
	}
	return o
}

func hasService(services []string, name string) bool {
	for _, s := range services {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

func (o *PortOwner) Short() string {
	if o.Exe == "" {
		return o.Name
	}
	return fmt.Sprintf("%s (%s, PID %d)", o.Name, o.Exe, o.PID)
}

// pidForPort scans a GetExtendedTcpTable result (a DWORD count followed by fixed-size rows).
// The local port sits in network byte order in the first two bytes of its DWORD; the PID is little-endian.
func pidForPort(buf []byte, rowSize, portOff, pidOff, port int) (int, bool) {
	if len(buf) < 4 {
		return 0, false
	}
	n := int(binary.LittleEndian.Uint32(buf))
	for i := 0; i < n; i++ {
		row := 4 + i*rowSize
		if row+rowSize > len(buf) {
			break
		}
		if int(buf[row+portOff])<<8|int(buf[row+portOff+1]) == port {
			return int(binary.LittleEndian.Uint32(buf[row+pidOff:])), true
		}
	}
	return 0, false
}
