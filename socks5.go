package main

import (
	"io"
	"log"
	"net"
	"sync"

	"golang.org/x/net/proxy"
)

func handleTCP(localConn net.Conn, dst string) {
	defer localConn.Close()

	// Connect through SOCKS5 proxy
	dialer, err := proxy.SOCKS5("tcp", *flagSocks5, nil, proxy.Direct)
	if err != nil {
		log.Printf("socks5 setup error: %v", err)
		return
	}

	remoteConn, err := dialer.Dial("tcp", dst)
	if err != nil {
		if *flagVerbose {
			log.Printf("socks5 connect %s: %v", dst, err)
		}
		return
	}
	defer remoteConn.Close()

	// Bidirectional relay
	relay(localConn, remoteConn)
}

func relay(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)

	copyAndClose := func(dst, src net.Conn) {
		defer wg.Done()
		io.Copy(dst, src)
		// Try half-close if supported
		if tc, ok := dst.(interface{ CloseWrite() error }); ok {
			tc.CloseWrite()
		}
	}

	go copyAndClose(b, a)
	go copyAndClose(a, b)
	wg.Wait()
}
