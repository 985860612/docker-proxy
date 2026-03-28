package main

import (
	"context"
	"fmt"
	"log"
	"os/exec"

	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

// macOS utun requires a 4-byte address family header before each IP packet.
const utunHeaderSize = 4

func createTUN(mtu int) (tun.Device, string, error) {
	dev, err := tun.CreateTUN("utun", mtu)
	if err != nil {
		return nil, "", fmt.Errorf("CreateTUN: %w", err)
	}
	name, err := dev.Name()
	if err != nil {
		dev.Close()
		return nil, "", fmt.Errorf("get TUN name: %w", err)
	}
	return dev, name, nil
}

func configureTUN(tunName, addr string) error {
	// ifconfig utunX 198.18.0.1 198.18.0.1 up
	cmd := exec.Command("ifconfig", tunName, addr, addr, "up")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ifconfig: %s: %w", string(out), err)
	}
	return nil
}

// startBridge starts two goroutines that shuttle packets between the OS TUN
// device and the gVisor channel endpoint. Returns a cancel function.
func startBridge(dev tun.Device, ep *channel.Endpoint, mtu int) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())

	// TUN -> gVisor stack
	go tunToStack(dev, ep, mtu)

	// gVisor stack -> TUN
	go stackToTUN(dev, ep, ctx)

	return cancel
}

func tunToStack(dev tun.Device, ep *channel.Endpoint, mtu int) {
	batchSize := dev.BatchSize()
	bufs := make([][]byte, batchSize)
	sizes := make([]int, batchSize)
	for i := range bufs {
		bufs[i] = make([]byte, mtu+utunHeaderSize)
	}

	for {
		n, err := dev.Read(bufs, sizes, utunHeaderSize)
		if err != nil {
			log.Printf("TUN read error: %v", err)
			return
		}
		for i := 0; i < n; i++ {
			if sizes[i] == 0 {
				continue
			}
			data := bufs[i][utunHeaderSize : utunHeaderSize+sizes[i]]
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
				Payload: buffer.MakeWithData(append([]byte(nil), data...)),
			})
			// Check IP version
			if len(data) > 0 {
				switch data[0] >> 4 {
				case 4:
					ep.InjectInbound(header.IPv4ProtocolNumber, pkt)
				case 6:
					ep.InjectInbound(header.IPv6ProtocolNumber, pkt)
				}
			}
			pkt.DecRef()
		}
	}
}

func stackToTUN(dev tun.Device, ep *channel.Endpoint, ctx context.Context) {
	for {
		pkt := ep.ReadContext(ctx)
		if pkt == nil {
			return
		}
		pktData := pkt.ToView().AsSlice()
		// Prepend 4-byte AF header for macOS utun
		buf := make([]byte, utunHeaderSize+len(pktData))
		// AF_INET = 2 (IPv4), AF_INET6 = 30 (IPv6) in network byte order on Darwin
		if len(pktData) > 0 {
			switch pktData[0] >> 4 {
			case 4:
				buf[3] = 2 // AF_INET
			case 6:
				buf[3] = 30 // AF_INET6
			}
		}
		copy(buf[utunHeaderSize:], pktData)
		bufs := [][]byte{buf}
		if _, err := dev.Write(bufs, utunHeaderSize); err != nil {
			if *flagVerbose {
				log.Printf("TUN write error: %v", err)
			}
		}
		pkt.DecRef()
	}
}
