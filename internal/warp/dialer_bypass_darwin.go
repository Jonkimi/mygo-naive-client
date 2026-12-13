//go:build darwin

package warp

import (
	"net"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func bindSocketToInterface(network string, ifIndex int, c syscall.RawConn) error {
	if ifIndex <= 0 {
		return nil
	}
	var opErr error
	if err := c.Control(func(fd uintptr) {
		if strings.HasSuffix(network, "6") {
			opErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, ifIndex)
			return
		}
		opErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, ifIndex)
	}); err != nil {
		return err
	}
	return opErr
}

type routeCmdOutput func(name string, args ...string) ([]byte, error)

func defaultRouteCmdOutput(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

func defaultPhysicalRouteInterfaceV4() string {
	return defaultPhysicalRouteInterfaceV4With(defaultRouteCmdOutput, interfaceExists)
}

func defaultPhysicalRouteInterfaceV6() string {
	return defaultPhysicalRouteInterfaceV6With(defaultRouteCmdOutput, interfaceExists)
}

func interfaceExists(name string) bool {
	_, err := net.InterfaceByName(name)
	return err == nil
}

func defaultPhysicalRouteInterfaceV4With(run routeCmdOutput, exists func(string) bool) string {
	out, err := run("route", "-n", "get", "default")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "interface:" {
			cand := strings.TrimSpace(fields[1])
			if !isVirtualTunInterface(cand) {
				return cand
			}
		}
	}
	// If default route is currently utun, inspect routing table for default gateway on physical interface.
	out2, err := run("netstat", "-rn", "-f", "inet")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out2), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && fields[0] == "default" {
			cand := fields[3]
			if !isVirtualTunInterface(cand) && exists(cand) {
				return cand
			}
		}
	}
	return ""
}

func defaultPhysicalRouteInterfaceV6With(run routeCmdOutput, exists func(string) bool) string {
	out, err := run("route", "-n", "get", "-inet6", "default")
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "interface:" {
				cand := strings.TrimSpace(fields[1])
				if !isVirtualTunInterface(cand) {
					return cand
				}
			}
		}
	}
	out2, err := run("netstat", "-rn", "-f", "inet6")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out2), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && fields[0] == "default" {
			cand := fields[3]
			if !isVirtualTunInterface(cand) && exists(cand) {
				return cand
			}
		}
	}
	return ""
}
