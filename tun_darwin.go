package main

import (
	"fmt"
	"os/exec"

	"golang.zx2c4.com/wireguard/tun"
)

const (
	// macOS utun requires a 4-byte address family header before each IP packet.
	tunHeaderSize  = 4
	tunDeviceName  = "utun"
)

func createTUN(mtu int) (tun.Device, string, error) {
	dev, err := tun.CreateTUN("utun", mtu)
	if err != nil {
		return nil, "", fmt.Errorf("CreateTUN: %w", err)
	}
	name, err := dev.Name()
	if err != nil {
		dev.Close()
		return nil, "", fmt.Errorf("get TUN name: %w", err)
	}
	return dev, name, nil
}

func configureTUN(tunName, addr string) error {
	cmd := exec.Command("ifconfig", tunName, addr, addr, "up")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ifconfig: %s: %w", string(out), err)
	}
	return nil
}

// writeTUNHeader writes the macOS utun 4-byte AF header.
func writeTUNHeader(hdr []byte, ipVersion byte) {
	// AF_INET = 2, AF_INET6 = 30 on Darwin (big-endian in the 4th byte)
	switch ipVersion {
	case 4:
		hdr[3] = 2
	case 6:
		hdr[3] = 30
	}
}
