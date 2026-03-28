package main

import (
	"context"
	"fmt"
	"log"

	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

// tunHeaderSize and tunDeviceName are platform-specific,
// see tun_darwin.go / tun_linux.go

func createTUN(mtu int) (tun.Device, string, error) {
	dev, err := tun.CreateTUN(tunDeviceName, mtu)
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

// configureTUN is platform-specific, see tun_darwin.go / tun_linux.go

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
	offset := tunHeaderSize
	batchSize := dev.BatchSize()
	bufs := make([][]byte, batchSize)
	sizes := make([]int, batchSize)
	for i := range bufs {
		bufs[i] = make([]byte, mtu+offset)
	}

	for {
		n, err := dev.Read(bufs, sizes, offset)
		if err != nil {
			log.Printf("TUN read error: %v", err)
			return
		}
		for i := 0; i < n; i++ {
			if sizes[i] == 0 {
				continue
			}
			data := bufs[i][offset : offset+sizes[i]]
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
				Payload: buffer.MakeWithData(append([]byte(nil), data...)),
			})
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
	offset := tunHeaderSize
	for {
		pkt := ep.ReadContext(ctx)
		if pkt == nil {
			return
		}
		pktData := pkt.ToView().AsSlice()
		buf := make([]byte, offset+len(pktData))
		// Platform-specific header is written by writeTUNHeader
		if len(pktData) > 0 {
			writeTUNHeader(buf[:offset], pktData[0]>>4)
		}
		copy(buf[offset:], pktData)
		bufs := [][]byte{buf}
		if _, err := dev.Write(bufs, offset); err != nil {
			if *flagVerbose {
				log.Printf("TUN write error: %v", err)
			}
		}
		pkt.DecRef()
	}
}
