package main

import (
	"fmt"
	"log"
	"net"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

func tcpipErr(err tcpip.Error) error {
	if err != nil {
		return fmt.Errorf("tcpip: %s", err)
	}
	return nil
}

func createStack(dev interface{}, tunAddr string, mtu int, proxyType, proxyAddr, dnsAddr string) (*stack.Stack, *channel.Endpoint, error) {
	// Create the gVisor userspace network stack
	s := stack.New(stack.Options{
		NetworkProtocols: []stack.NetworkProtocolFactory{
			ipv4.NewProtocol,
		},
		TransportProtocols: []stack.TransportProtocolFactory{
			tcp.NewProtocol,
			udp.NewProtocol,
			icmp.NewProtocol4,
		},
	})

	// Create channel endpoint (bridge between TUN and netstack)
	ep := channel.New(512, uint32(mtu), "")

	// Create NIC
	const nicID tcpip.NICID = 1
	if err := s.CreateNIC(nicID, ep); err != nil {
		return nil, nil, tcpipErr(err)
	}

	// Enable promiscuous mode - accept packets for any destination IP
	if err := s.SetPromiscuousMode(nicID, true); err != nil {
		return nil, nil, tcpipErr(err)
	}

	// Enable spoofing - allow sending from any source IP
	if err := s.SetSpoofing(nicID, true); err != nil {
		return nil, nil, tcpipErr(err)
	}

	// Add TUN address to the NIC
	ip := net.ParseIP(tunAddr).To4()
	addr := tcpip.AddrFromSlice(ip)
	protoAddr := tcpip.ProtocolAddress{
		Protocol: ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{
			Address:   addr,
			PrefixLen: 15, // /15 covers 198.18.0.0 - 198.19.255.255
		},
	}
	if err := s.AddProtocolAddress(nicID, protoAddr, stack.AddressProperties{}); err != nil {
		return nil, nil, tcpipErr(err)
	}

	// Set default route: all traffic goes through our NIC
	s.SetRouteTable([]tcpip.Route{{
		Destination: header.IPv4EmptySubnet,
		NIC:         nicID,
	}})

	// Set up TCP forwarder - intercepts all TCP connections
	// Set TCP receive buffer size
	{
		opt := tcpip.TCPReceiveBufferSizeRangeOption{
			Min:     4096,
			Default: 212992,
			Max:     4194304,
		}
		s.SetTransportProtocolOption(tcp.ProtocolNumber, &opt)
	}
	{
		opt := tcpip.TCPSendBufferSizeRangeOption{
			Min:     4096,
			Default: 212992,
			Max:     4194304,
		}
		s.SetTransportProtocolOption(tcp.ProtocolNumber, &opt)
	}

	tcpFwd := tcp.NewForwarder(s, 0, 4096, func(r *tcp.ForwarderRequest) {
		id := r.ID()
		var wq waiter.Queue
		endpoint, tcpErr := r.CreateEndpoint(&wq)
		if tcpErr != nil {
			r.Complete(true) // send RST
			return
		}
		r.Complete(false)
		conn := gonet.NewTCPConn(&wq, endpoint)

		dstIP := id.LocalAddress.String()
		dstPort := itoa(int(id.LocalPort))

		// If the destination is a fake IP, resolve it to the original domain
		host := dstIP
		if domain := fakePool.lookup(dstIP); domain != "" {
			host = domain
		}
		dst := net.JoinHostPort(host, dstPort)

		if *flagVerbose {
			log.Printf("TCP: %s -> %s", id.RemoteAddress, dst)
		}
		go handleTCP(conn, dst, proxyType, proxyAddr)
	})
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpFwd.HandlePacket)

	// Set up UDP forwarder - intercepts all UDP packets
	udpFwd := udp.NewForwarder(s, func(r *udp.ForwarderRequest) {
		id := r.ID()
		var wq waiter.Queue
		endpoint, udpErr := r.CreateEndpoint(&wq)
		if udpErr != nil {
			return
		}
		conn := gonet.NewUDPConn(&wq, endpoint)

		if id.LocalPort == 53 {
			go handleDNS(conn)
		} else {
			if *flagVerbose {
				log.Printf("UDP: %s:%d -> %s:%d (dropped, non-DNS)",
					id.RemoteAddress, id.RemotePort, id.LocalAddress, id.LocalPort)
			}
			conn.Close()
		}
	})
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udpFwd.HandlePacket)

	return s, ep, nil
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}
