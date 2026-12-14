package main

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

func TestPidForPortIPv4Table(t *testing.T) {
	// Two MIB_TCPROW_OWNER_PID rows: 0.0.0.0:135 (PID 1000) and 127.0.0.1:39231 (PID 4321).
	buf := make([]byte, 4+2*24)
	binary.LittleEndian.PutUint32(buf, 2)
	row := func(i, port, pid int) {
		off := 4 + i*24
		binary.LittleEndian.PutUint32(buf[off:], 2) // LISTEN
		buf[off+8], buf[off+9] = byte(port>>8), byte(port)
		binary.LittleEndian.PutUint32(buf[off+20:], uint32(pid))
	}
	row(0, 135, 1000)
	row(1, 39231, 4321)
	if pid, ok := pidForPort(buf, 24, 8, 20, 39231); !ok || pid != 4321 {
		t.Fatalf("got %d %v", pid, ok)
	}
	if _, ok := pidForPort(buf, 24, 8, 20, 39232); ok {
		t.Fatal("found a port that isn't there")
	}
	if _, ok := pidForPort(buf[:30], 24, 8, 20, 39231); ok {
		t.Fatal("read past a truncated table")
	}
}

func TestPidForPortIPv6Table(t *testing.T) {
	buf := make([]byte, 4+56)
	binary.LittleEndian.PutUint32(buf, 1)
	buf[4+20], buf[4+21] = 39250>>8, 39250&0xff
	binary.LittleEndian.PutUint32(buf[4+52:], 777)
	if pid, ok := pidForPort(buf, 56, 20, 52, 39250); !ok || pid != 777 {
		t.Fatalf("got %d %v", pid, ok)
	}
}

func TestBusyMessages(t *testing.T) {
	r := route{39231, "http"}
	cases := []struct {
		owner *PortOwner
		want  []string
	}{
		{describeOwner(5120, `C:\Program Files\Lumia Stream\Lumia Stream.exe`, "", nil), []string{"Lumia Stream (Lumia Stream.exe, PID 5120)", "Close Lumia Stream on this PC"}},
		{describeOwner(9000, `C:\Tools\LumiaBridge.exe`, "", nil), []string{"another copy of the 2-PC Bridge app", "Quit the other copy"}},
		{describeOwner(4, "", "", nil), []string{"HTTP.sys", "netsh http show urlacl"}},
		{describeOwner(1234, "", "", nil), []string{"without admin rights (PID 1234)"}},
		{describeOwner(4000, "", "svchost.exe", []string{"iphlpsvc"}), []string{"IP Helper service", "svchost.exe, PID 4000", "netsh interface portproxy delete v4tov4 listenaddress=127.0.0.1 listenport=39231"}},
		{describeOwner(4100, "", "svchost.exe", []string{"Dnscache", "nlasvc"}), []string{"Windows service Dnscache, nlasvc (svchost.exe, PID 4100)"}},
		{describeOwner(4200, "", "Lumia Stream.exe", nil), []string{"Lumia Stream (Lumia Stream.exe, PID 4200)"}},
		{describeOwner(77, `D:\Games\SomeGame.exe`, "", nil), []string{"used by SomeGame (SomeGame.exe, PID 77)", "Close it on this PC"}},
	}
	for _, c := range cases {
		msg := busyMessage(r, c.owner, errors.New("bind: address already in use"))
		for _, w := range c.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%q does not contain %q", msg, w)
			}
		}
	}
	if msg := busyMessage(r, nil, errors.New("x")); !strings.Contains(msg, "in use by another program") {
		t.Error(msg)
	}
}
