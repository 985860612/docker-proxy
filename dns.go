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
	// For AAAA (type 28) and others, return empty answer (NOERROR, 0 answers)
	// to avoid IPv6 and signal domain exists but no record of this type
	if qtype != 1 {
		resp := make([]byte, n)
		copy(resp, query)
		resp[2] = 0x81 // QR=1, RD=1
		resp[3] = 0x80 // RA=1, RCODE=0 (NOERROR)
		resp[6], resp[7] = 0, 0 // ANCOUNT = 0
		resp[8], resp[9] = 0, 0 // NSCOUNT = 0
		resp[10], resp[11] = 0, 0 // ARCOUNT = 0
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
