package main

import (
	"fmt"
	"log"
	"net"
	"os/exec"
	"strings"
)

var (
	savedGateway   string
	savedInterface string
)

// saveRoutes captures the current default gateway before we modify routing.
func saveRoutes() error {
	out, err := exec.Command("route", "-n", "get", "default").Output()
	if err != nil {
		return fmt.Errorf("route get default: %w", err)
	}

	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "gateway:") {
			savedGateway = strings.TrimSpace(strings.TrimPrefix(line, "gateway:"))
		}
		if strings.HasPrefix(line, "interface:") {
			savedInterface = strings.TrimSpace(strings.TrimPrefix(line, "interface:"))
		}
	}

	if savedGateway == "" {
		return fmt.Errorf("could not determine default gateway")
	}
	return nil
}

// setupRoutes configures the routing table to send all traffic through the TUN.
//
// Strategy: add 0.0.0.0/1 + 128.0.0.0/1 through the TUN device.
// These are more specific than the default 0.0.0.0/0 route, so they take
// priority without deleting the original default route.
//
// We also add host routes for the SOCKS5 proxy IP and DNS server IP
// via the original gateway to avoid routing loops.
func setupRoutes(tunName, socks5Addr, dnsAddr string) error {
	socks5IP, _, _ := net.SplitHostPort(socks5Addr)
	dnsIP, _, _ := net.SplitHostPort(dnsAddr)

	commands := [][]string{
		// Host route for SOCKS5 proxy -> original gateway (avoid loop)
		{"route", "add", "-host", socks5IP, savedGateway},
		// Host route for DNS server -> original gateway (avoid loop)
		{"route", "add", "-host", dnsIP, savedGateway},
		// Route all traffic through TUN (two halves of address space)
		{"route", "add", "-net", "0.0.0.0/1", "-interface", tunName},
		{"route", "add", "-net", "128.0.0.0/1", "-interface", tunName},
	}

	for _, args := range commands {
		cmd := exec.Command(args[0], args[1:]...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%v: %s: %w", args, string(out), err)
		}
	}

	return nil
}

// restoreRoutes removes the routes we added.
func restoreRoutes(socks5Addr, dnsAddr string) {
	socks5IP, _, _ := net.SplitHostPort(socks5Addr)
	dnsIP, _, _ := net.SplitHostPort(dnsAddr)

	commands := [][]string{
		{"route", "delete", "-net", "0.0.0.0/1"},
		{"route", "delete", "-net", "128.0.0.0/1"},
		{"route", "delete", "-host", socks5IP},
		{"route", "delete", "-host", dnsIP},
	}

	for _, args := range commands {
		cmd := exec.Command(args[0], args[1:]...)
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("restore route %v: %s: %v", args, string(out), err)
		}
	}
}
