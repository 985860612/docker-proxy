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

	query := buf[:n]
	domain := parseDNSName(query)
	qtype := getDNSQueryType(query)

	if *flagVerbose {
		log.Printf("DNS query: %s (type=%d)", domain, qtype)
	}

	// Only handle A records (type 1) with fake IP
	// For AAAA (type 28) and others, return empty response to avoid IPv6 issues
	if qtype != 1 {
		// Return NXDOMAIN for non-A queries
		resp := make([]byte, n)
		copy(resp, query)
		resp[2] = 0x81 // QR=1, RD=1
		resp[3] = 0x83 // RA=1, RCODE=3 (NXDOMAIN)
		resp[6], resp[7] = 0, 0 // ANCOUNT = 0
		localConn.Write(resp)
		return
	}

	// Allocate a fake IP for this domain
	fakeIP, err := fakePool.allocate(domain)
	if err != nil {
		log.Printf("DNS fake IP alloc error for %s: %v", domain, err)
		return
	}

	if *flagVerbose {
		log.Printf("DNS: %s -> %s (fake)", domain, fakeIP)
	}

	// Build and send fake DNS response
	resp, err := buildDNSResponse(query, fakeIP)
	if err != nil {
		log.Printf("DNS build response error: %v", err)
		return
	}

	localConn.Write(resp)
}
