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
	flagSocks5  = flag.String("socks5", "127.0.0.1:1080", "upstream SOCKS5 proxy address")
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

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Printf("starting tunproxy: socks5=%s dns=%s", *flagSocks5, *flagDNS)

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
	s, ep, err := createStack(dev, *flagTunAddr, *flagMTU, *flagSocks5, *flagDNS)
	if err != nil {
		log.Fatalf("failed to create stack: %v", err)
	}
	defer s.Close()

	// Step 5: Start TUN <-> Stack packet bridge
	ctx := startBridge(dev, ep, *flagMTU)

	// Step 6: Setup routes
	if err := setupRoutes(tunName, *flagSocks5, *flagDNS); err != nil {
		restoreRoutes(*flagSocks5, *flagDNS)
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
	restoreRoutes(*flagSocks5, *flagDNS)
	log.Println("routes restored, bye")
}
