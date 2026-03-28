package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

var (
	flagProxy   = flag.String("proxy", "http://127.0.0.1:1080", "upstream proxy address (http://host:port or socks5://host:port)")
	flagDomains = flag.String("domains", "", "comma-separated domain suffixes to proxy (e.g. docker.io,google.com). empty = proxy all")
	flagDNS     = flag.String("dns", "8.8.8.8:53", "DNS server address for non-proxied domains")
	flagTunAddr = flag.String("addr", "198.18.0.1", "TUN device IP address")
	flagMTU     = flag.Int("mtu", 1500, "TUN device MTU")
	flagVerbose = flag.Bool("v", false, "verbose logging")
)

// proxyDomains holds the list of domain suffixes to proxy.
// Empty means proxy everything.
var proxyDomains []string

func main() {
	flag.Parse()

	if os.Getuid() != 0 {
		fmt.Fprintln(os.Stderr, "error: must run as root (use sudo)")
		os.Exit(1)
	}

	// Parse domain rules
	if *flagDomains != "" {
		for _, d := range strings.Split(*flagDomains, ",") {
			d = strings.TrimSpace(strings.ToLower(d))
			if d != "" {
				proxyDomains = append(proxyDomains, d)
			}
		}
	}

	proxyType, proxyAddr := parseProxyURL(*flagProxy)

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	if len(proxyDomains) > 0 {
		log.Printf("starting tunproxy: proxy=%s (%s) domains=%s", proxyAddr, proxyType, strings.Join(proxyDomains, ","))
	} else {
		log.Printf("starting tunproxy: proxy=%s (%s) mode=global", proxyAddr, proxyType)
	}

	// Step 1: Save current routes
	if err := saveRoutes(); err != nil {
		log.Fatalf("failed to save routes: %v", err)
	}
	log.Printf("saved default gateway: %s via %s", savedGateway, savedInterface)

	// Step 2: Create TUN device
	dev, tunName, err := createTUN(*flagMTU)
	if err != nil {
		log.Fatalf("failed to create TUN: %v", err)
	}
	defer dev.Close()
	log.Printf("created TUN device: %s", tunName)

	// Step 3: Configure TUN interface IP
	if err := configureTUN(tunName, *flagTunAddr); err != nil {
		log.Fatalf("failed to configure TUN: %v", err)
	}

	// Step 4: Create gVisor network stack
	s, ep, err := createStack(dev, *flagTunAddr, *flagMTU, proxyType, proxyAddr, *flagDNS)
	if err != nil {
		log.Fatalf("failed to create stack: %v", err)
	}
	defer s.Close()

	// Step 5: Start TUN <-> Stack packet bridge
	ctx := startBridge(dev, ep, *flagMTU)

	// Step 6: Setup routes
	if err := setupRoutes(tunName, proxyAddr, *flagDNS); err != nil {
		restoreRoutes(proxyAddr, *flagDNS)
		log.Fatalf("failed to setup routes: %v", err)
	}

	if len(proxyDomains) > 0 {
		log.Println("routes configured, only matched domains go through proxy")
	} else {
		log.Println("routes configured, all traffic goes through proxy")
	}
	log.Println("press Ctrl+C to stop")

	// Wait for signal
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig

	log.Println("shutting down...")
	ctx()
	restoreRoutes(proxyAddr, *flagDNS)
	log.Println("routes restored, bye")
}

// shouldProxy checks if a domain should be proxied.
// Returns true if proxyDomains is empty (proxy all) or domain matches any suffix.
func shouldProxy(domain string) bool {
	if len(proxyDomains) == 0 {
		return true
	}
	domain = strings.ToLower(domain)
	for _, suffix := range proxyDomains {
		if domain == suffix || strings.HasSuffix(domain, "."+suffix) {
			return true
		}
	}
	return false
}
