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
	out, err := exec.Command("ip", "route", "show", "default").Output()
	if err != nil {
		return fmt.Errorf("ip route show default: %w", err)
	}

	fields := strings.Fields(strings.TrimSpace(string(out)))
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

// setupRoutes configures routing.
//
// Split mode (-domains set): only fake IP range (198.18.0.0/15) goes through TUN.
// The TUN interface already has this route from 'ip addr add'. Only DNS is redirected
// via resolvectl. Non-matching domains get real IPs that route normally.
//
// Global mode (-domains empty): all traffic goes through TUN via 0.0.0.0/1 + 128.0.0.0/1.
func setupRoutes(tunName, proxyAddr, dnsAddr string) error {
	proxyIP, _, _ := net.SplitHostPort(proxyAddr)
	dnsIP, _, _ := net.SplitHostPort(dnsAddr)

	var commands [][]string

	if len(proxyDomains) == 0 {
		// Global mode: route everything through TUN
		commands = [][]string{
			{"ip", "route", "add", proxyIP + "/32", "via", savedGateway, "dev", savedInterface},
			{"ip", "route", "add", dnsIP + "/32", "via", savedGateway, "dev", savedInterface},
			{"ip", "route", "add", "0.0.0.0/1", "dev", tunName},
			{"ip", "route", "add", "128.0.0.0/1", "dev", tunName},
		}
	} else {
		// Split mode: only need host route for DNS server bypass
		// Fake IP range (198.18.0.0/15) is already routed through TUN by configureTUN
		commands = [][]string{
			{"ip", "route", "add", dnsIP + "/32", "via", savedGateway, "dev", savedInterface},
		}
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
func restoreRoutes(proxyAddr, dnsAddr string) {
	proxyIP, _, _ := net.SplitHostPort(proxyAddr)
	dnsIP, _, _ := net.SplitHostPort(dnsAddr)

	var commands [][]string

	if len(proxyDomains) == 0 {
		commands = [][]string{
			{"ip", "route", "del", "0.0.0.0/1"},
			{"ip", "route", "del", "128.0.0.0/1"},
			{"ip", "route", "del", proxyIP + "/32"},
			{"ip", "route", "del", dnsIP + "/32"},
		}
	} else {
		commands = [][]string{
			{"ip", "route", "del", dnsIP + "/32"},
		}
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
