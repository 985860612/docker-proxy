package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"sync"
)

// fakeIPPool manages a pool of fake IPs in the 198.18.0.0/15 range.
// Each DNS query gets a unique fake IP that maps back to the original domain.
type fakeIPPool struct {
	mu       sync.RWMutex
	ipToDomain map[string]string // fake IP -> domain
	domainToIP map[string]string // domain -> fake IP
	nextIP     uint32            // next IP to allocate
	baseIP     uint32            // 198.18.0.0
	maxIP      uint32            // 198.19.255.255
}

var fakePool = &fakeIPPool{
	ipToDomain: make(map[string]string),
	domainToIP: make(map[string]string),
	// 198.18.0.0/15 range, skip .0.0-.0.9 (reserved for TUN interface and DNS)
	baseIP: ipToUint32(net.IPv4(198, 18, 0, 10)),
	nextIP: ipToUint32(net.IPv4(198, 18, 0, 10)),
	maxIP:  ipToUint32(net.IPv4(198, 19, 255, 254)),
}

func ipToUint32(ip net.IP) uint32 {
	ip = ip.To4()
	return binary.BigEndian.Uint32(ip)
}

func uint32ToIP(n uint32) net.IP {
	ip := make(net.IP, 4)
	binary.BigEndian.PutUint32(ip, n)
	return ip
}

// allocate returns a fake IP for the given domain.
// If the domain already has a fake IP, return it.
func (p *fakeIPPool) allocate(domain string) (net.IP, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if ip, ok := p.domainToIP[domain]; ok {
		return net.ParseIP(ip).To4(), nil
	}

	if p.nextIP > p.maxIP {
		// Wrap around and reuse
		p.nextIP = p.baseIP
	}

	ip := uint32ToIP(p.nextIP)
	ipStr := ip.String()
	p.nextIP++

	// If this IP was already mapped to another domain, remove the old mapping
	if oldDomain, ok := p.ipToDomain[ipStr]; ok {
		delete(p.domainToIP, oldDomain)
	}

	p.ipToDomain[ipStr] = domain
	p.domainToIP[domain] = ipStr

	return ip, nil
}

// lookup returns the domain for a fake IP, or empty string if not found.
func (p *fakeIPPool) lookup(ip string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.ipToDomain[ip]
}

// isFakeIP checks if an IP is in the fake IP range.
func (p *fakeIPPool) isFakeIP(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	ip = ip.To4()
	if ip == nil {
		return false
	}
	n := ipToUint32(ip)
	return n >= p.baseIP && n <= p.maxIP
}

// buildDNSResponse creates a minimal DNS response with the given fake IP.
func buildDNSResponse(query []byte, fakeIP net.IP) ([]byte, error) {
	if len(query) < 12 {
		return nil, fmt.Errorf("query too short")
	}

	// Find end of question section
	pos := 12
	for pos < len(query) {
		labelLen := int(query[pos])
		if labelLen == 0 {
			pos++ // null terminator
			pos += 4 // QTYPE + QCLASS
			break
		}
		pos += 1 + labelLen
	}

	if pos > len(query) {
		return nil, fmt.Errorf("malformed DNS query")
	}

	// Answer: pointer to name in query + A record
	answer := []byte{
		0xC0, 0x0C, // pointer to name at offset 12
		0x00, 0x01, // TYPE A
		0x00, 0x01, // CLASS IN
		0x00, 0x00, 0x00, 0x3C, // TTL = 60 seconds
		0x00, 0x04, // RDLENGTH = 4
	}
	answer = append(answer, fakeIP.To4()...)

	// Build response: header + question (from query) + answer
	resp := make([]byte, pos+len(answer))
	copy(resp[:pos], query[:pos])

	// Set response flags
	resp[2] = 0x81 // QR=1, Opcode=0, AA=0, TC=0, RD=1
	resp[3] = 0x80 // RA=1, Z=0, RCODE=0

	// QDCOUNT = 1 (keep from query)
	resp[4] = 0
	resp[5] = 1
	// ANCOUNT = 1
	resp[6] = 0
	resp[7] = 1
	// NSCOUNT = 0
	resp[8] = 0
	resp[9] = 0
	// ARCOUNT = 0
	resp[10] = 0
	resp[11] = 0

	copy(resp[pos:], answer)

	return resp, nil
}

// parseDNSName extracts the queried domain name from a DNS query.
func parseDNSName(query []byte) string {
	if len(query) < 13 {
		return ""
	}
	pos := 12
	var name string
	for pos < len(query) {
		labelLen := int(query[pos])
		if labelLen == 0 {
			break
		}
		pos++
		if pos+labelLen > len(query) {
			return ""
		}
		if name != "" {
			name += "."
		}
		name += string(query[pos : pos+labelLen])
		pos += labelLen
	}
	return name
}

// getDNSQueryType returns the query type (A=1, AAAA=28, etc.)
func getDNSQueryType(query []byte) uint16 {
	if len(query) < 13 {
		return 0
	}
	pos := 12
	for pos < len(query) {
		labelLen := int(query[pos])
		if labelLen == 0 {
			pos++ // null terminator
			if pos+2 > len(query) {
				return 0
			}
			return binary.BigEndian.Uint16(query[pos : pos+2])
		}
		pos += 1 + labelLen
	}
	return 0
}
