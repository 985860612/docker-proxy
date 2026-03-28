package main

import (
	"fmt"
	"os/exec"
)

const (
	// Linux TUN devices deliver raw IP packets with no extra header.
	tunHeaderSize  = 0
	tunDeviceName  = "tun0"
)

func configureTUN(tunName, addr string) error {
	// ip addr add 198.18.0.1/15 dev tun0
	cmd := exec.Command("ip", "addr", "add", addr+"/15", "dev", tunName)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ip addr add: %s: %w", string(out), err)
	}
	// ip link set tun0 up
	cmd = exec.Command("ip", "link", "set", tunName, "up")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ip link set up: %s: %w", string(out), err)
	}
	return nil
}

// writeTUNHeader is a no-op on Linux (no extra header needed).
func writeTUNHeader(hdr []byte, ipVersion byte) {}
