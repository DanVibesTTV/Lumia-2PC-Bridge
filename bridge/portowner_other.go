//go:build !windows && !linux

package main

import (
	"errors"
	"syscall"
)

func findPortOwner(int) *PortOwner { return nil }

func isAccessDenied(err error) bool { return errors.Is(err, syscall.EACCES) }

const reservedPortHelp = "the system refused the port (permission denied)"
