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
	// ip route show default -> "default via 192.168.1.1 dev eth0 ..."
	out, err := exec.Command("ip", "route", "show", "default").Output()
	if err != nil {
		return fmt.Errorf("ip route show default: %w", err)
	}

	fields := strings.Fields(strings.TrimSpace(string(out)))
	// Parse: default via <gateway> dev <interface> ...
	for i, f := range fields {
		if f == "via" && i+1 < len(fields) {
			savedGateway = fields[i+1]
		}
		if f == "dev" && i+1 < len(fields) {
			savedInterface = fields[i+1]
		}
	}

	if savedGateway == "" {
		return fmt.Errorf("could not determine default gateway")
	}
	return nil
}

// setupRoutes configures the routing table to send all traffic through the TUN.
func setupRoutes(tunName, socks5Addr, dnsAddr string) error {
	socks5IP, _, _ := net.SplitHostPort(socks5Addr)
	dnsIP, _, _ := net.SplitHostPort(dnsAddr)

	commands := [][]string{
		// Host route for SOCKS5 proxy -> original gateway (avoid loop)
		{"ip", "route", "add", socks5IP + "/32", "via", savedGateway, "dev", savedInterface},
		// Host route for DNS server -> original gateway (avoid loop)
		{"ip", "route", "add", dnsIP + "/32", "via", savedGateway, "dev", savedInterface},
		// Route all traffic through TUN (two halves of address space)
		{"ip", "route", "add", "0.0.0.0/1", "dev", tunName},
		{"ip", "route", "add", "128.0.0.0/1", "dev", tunName},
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
		{"ip", "route", "del", "0.0.0.0/1"},
		{"ip", "route", "del", "128.0.0.0/1"},
		{"ip", "route", "del", socks5IP + "/32"},
		{"ip", "route", "del", dnsIP + "/32"},
	}

	for _, args := range commands {
		cmd := exec.Command(args[0], args[1:]...)
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("restore route %v: %s: %v", args, string(out), err)
		}
	}

	// Revert DNS settings on tun0
	exec.Command("resolvectl", "revert", "tun0").Run()
}
