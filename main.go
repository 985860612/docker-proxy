package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

var (
	flagProxy   = flag.String("proxy", "http://127.0.0.1:1080", "upstream proxy address (http://host:port or socks5://host:port)")
	flagDNS     = flag.String("dns", "8.8.8.8:53", "DNS server address")
	flagTunAddr = flag.String("addr", "198.18.0.1", "TUN device IP address")
	flagMTU     = flag.Int("mtu", 1500, "TUN device MTU")
	flagVerbose = flag.Bool("v", false, "verbose logging")
)

func main() {
	flag.Parse()

	if os.Getuid() != 0 {
		fmt.Fprintln(os.Stderr, "error: must run as root (use sudo)")
		os.Exit(1)
	}

	proxyType, proxyAddr := parseProxyURL(*flagProxy)

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Printf("starting tunproxy: proxy=%s (%s) dns=%s", proxyAddr, proxyType, *flagDNS)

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
	log.Println("routes configured, all traffic now goes through TUN")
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
