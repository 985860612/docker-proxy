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

func setupRoutes(tunName, proxyAddr, dnsAddr string) error {
	proxyIP, _, _ := net.SplitHostPort(proxyAddr)
	dnsIP, _, _ := net.SplitHostPort(dnsAddr)

	var commands [][]string

	if len(proxyDomains) == 0 {
		// Global mode
		commands = [][]string{
			{"route", "add", "-host", proxyIP, savedGateway},
			{"route", "add", "-host", dnsIP, savedGateway},
			{"route", "add", "-net", "0.0.0.0/1", "-interface", tunName},
			{"route", "add", "-net", "128.0.0.0/1", "-interface", tunName},
		}
	} else {
		// Split mode: only DNS bypass route needed
		commands = [][]string{
			{"route", "add", "-host", dnsIP, savedGateway},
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

func restoreRoutes(proxyAddr, dnsAddr string) {
	proxyIP, _, _ := net.SplitHostPort(proxyAddr)
	dnsIP, _, _ := net.SplitHostPort(dnsAddr)

	var commands [][]string

	if len(proxyDomains) == 0 {
		commands = [][]string{
			{"route", "delete", "-net", "0.0.0.0/1"},
			{"route", "delete", "-net", "128.0.0.0/1"},
			{"route", "delete", "-host", proxyIP},
			{"route", "delete", "-host", dnsIP},
		}
	} else {
		commands = [][]string{
			{"route", "delete", "-host", dnsIP},
		}
	}

	for _, args := range commands {
		cmd := exec.Command(args[0], args[1:]...)
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("restore route %v: %s: %v", args, string(out), err)
		}
	}
}
