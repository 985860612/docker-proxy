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

	// For AAAA (type 28) and other non-A queries:
	// If domain should be proxied, return NOERROR with 0 answers (force IPv4)
	// If domain should not be proxied, forward to real DNS
	if qtype != 1 {
		if shouldProxy(domain) {
			resp := make([]byte, n)
			copy(resp, query)
			resp[2] = 0x81 // QR=1, RD=1
			resp[3] = 0x80 // RA=1, RCODE=0 (NOERROR)
			resp[6], resp[7] = 0, 0   // ANCOUNT = 0
			resp[8], resp[9] = 0, 0   // NSCOUNT = 0
			resp[10], resp[11] = 0, 0 // ARCOUNT = 0
			localConn.Write(resp)
			return
		}
		// Non-proxied domain: forward to real DNS
		forwardDNS(localConn, query)
		return
	}

	// A record query
	if !shouldProxy(domain) {
		// Not in proxy list: forward to real DNS, return real IP
		if *flagVerbose {
			log.Printf("DNS: %s -> real DNS (direct)", domain)
		}
		forwardDNS(localConn, query)
		return
	}

	// Domain should be proxied: allocate fake IP
	fakeIP, err := fakePool.allocate(domain)
	if err != nil {
		log.Printf("DNS fake IP alloc error for %s: %v", domain, err)
		return
	}

	if *flagVerbose {
		log.Printf("DNS: %s -> %s (proxy)", domain, fakeIP)
	}

	resp, err := buildDNSResponse(query, fakeIP)
	if err != nil {
		log.Printf("DNS build response error: %v", err)
		return
	}

	localConn.Write(resp)
}

// forwardDNS forwards a DNS query to the real upstream DNS server.
func forwardDNS(localConn net.Conn, query []byte) {
	dnsConn, err := net.DialTimeout("udp", *flagDNS, 5*time.Second)
	if err != nil {
		log.Printf("DNS forward dial error: %v", err)
		return
	}
	defer dnsConn.Close()

	dnsConn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := dnsConn.Write(query); err != nil {
		log.Printf("DNS forward write error: %v", err)
		return
	}

	buf := make([]byte, 4096)
	n, err := dnsConn.Read(buf)
	if err != nil {
		log.Printf("DNS forward read error: %v", err)
		return
	}

	localConn.Write(buf[:n])
}
