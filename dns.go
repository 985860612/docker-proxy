package main

import (
	"log"
	"net"
	"time"
)

func handleDNS(localConn net.Conn) {
	defer localConn.Close()

	buf := make([]byte, 4096)
	localConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := localConn.Read(buf)
	if err != nil {
		return
	}

	if *flagVerbose {
		log.Printf("DNS query: %d bytes", n)
	}

	// Forward DNS query directly to the configured DNS server
	// (bypassing SOCKS5 for reliability and speed)
	dnsConn, err := net.DialTimeout("udp", *flagDNS, 5*time.Second)
	if err != nil {
		log.Printf("DNS dial error: %v", err)
		return
	}
	defer dnsConn.Close()

	dnsConn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := dnsConn.Write(buf[:n]); err != nil {
		log.Printf("DNS write error: %v", err)
		return
	}

	n, err = dnsConn.Read(buf)
	if err != nil {
		log.Printf("DNS read error: %v", err)
		return
	}

	localConn.Write(buf[:n])
}
