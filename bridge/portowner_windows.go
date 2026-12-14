//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

const (
	afInet                   = 2
	afInet6                  = 23
	tcpTableOwnerPIDListener = 3
	errorInsufficientBuffer  = 122
	wsaEACCES                = syscall.Errno(10013)
	tcpRowOwnerPIDSize       = 24 // MIB_TCPROW_OWNER_PID
	tcp6RowOwnerPIDSize      = 56 // MIB_TCP6ROW_OWNER_PID
	tcpRowLocalPortOffset    = 8
	tcpRowPIDOffset          = 20
	tcp6RowLocalPortOffset   = 20
	tcp6RowPIDOffset         = 52
)

func listenerTable(family uint32) []byte {
	size := uint32(16 * 1024)
	for i := 0; i < 4; i++ {
		buf := make([]byte, size)
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tcpTableOwnerPIDListener, 0)
		if r == 0 {
			return buf[:size]
		}
		if r != errorInsufficientBuffer {
			return nil
		}
		size += 4096
	}
	return nil
}

// findPortOwner returns the process listening on a local TCP port, or nil if none is found.
func findPortOwner(port int) *PortOwner {
	tables := []struct {
		family                   uint32
		rowSize, portOff, pidOff int
	}{
		{afInet, tcpRowOwnerPIDSize, tcpRowLocalPortOffset, tcpRowPIDOffset},
		{afInet6, tcp6RowOwnerPIDSize, tcp6RowLocalPortOffset, tcp6RowPIDOffset},
	}
	for _, t := range tables {
		buf := listenerTable(t.family)
		if len(buf) < 4 {
			continue
		}
		if pid, ok := pidForPort(buf, t.rowSize, t.portOff, t.pidOff, port); ok {
			return describeOwner(pid, processPath(pid))
		}
	}
	return nil
}

func processPath(pid int) string {
	if pid <= 4 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func isAccessDenied(err error) bool {
	return errors.Is(err, wsaEACCES) || errors.Is(err, windows.WSAEACCES)
}

const reservedPortHelp = "Windows reserves this port (an excluded port range, often from Hyper-V, WSL or Docker). See which ranges are reserved with: netsh int ipv4 show excludedportrange protocol=tcp"
