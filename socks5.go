package main

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"strings"
	"sync"

	"golang.org/x/net/proxy"
)

// proxyAuth holds proxy authentication credentials.
var proxyAuth *ProxyAuth

// ProxyAuth stores username and password for proxy authentication.
type ProxyAuth struct {
	Username string
	Password string
}

// parseProxyURL parses "http://host:port" or "socks5://user:pass@host:port" into type, addr,
// and extracts authentication credentials if present.
func parseProxyURL(raw string) (proxyType, addr string) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		log.Fatalf("invalid proxy URL %q: %v", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	host := u.Host

	// Extract auth from URL (e.g. socks5://user:pass@host:port)
	if u.User != nil {
		username := u.User.Username()
		password, _ := u.User.Password()
		if username != "" {
			proxyAuth = &ProxyAuth{Username: username, Password: password}
		}
	}

	switch scheme {
	case "socks5", "socks5h":
		return "socks5", host
	case "http", "https":
		return "http", host
	default:
		log.Fatalf("unsupported proxy scheme: %s (use http or socks5)", scheme)
		return "", ""
	}
}

func handleTCP(localConn net.Conn, dst, proxyType, proxyAddr string) {
	defer localConn.Close()

	var remoteConn net.Conn
	var err error

	switch proxyType {
	case "socks5":
		remoteConn, err = dialSOCKS5(proxyAddr, dst)
	case "http":
		remoteConn, err = dialHTTPConnect(proxyAddr, dst)
	default:
		log.Printf("unknown proxy type: %s", proxyType)
		return
	}

	if err != nil {
		if *flagVerbose {
			log.Printf("[proxy] %s %s: %v", proxyType, dst, err)
		}
		return
	}
	defer remoteConn.Close()

	if *flagVerbose {
		log.Printf("[proxy] %s -> %s", dst, proxyType)
	}
	relay(localConn, remoteConn)
}

func dialSOCKS5(proxyAddr, dst string) (net.Conn, error) {
	var auth *proxy.Auth
	if proxyAuth != nil {
		auth = &proxy.Auth{User: proxyAuth.Username, Password: proxyAuth.Password}
	}
	dialer, err := proxy.SOCKS5("tcp", proxyAddr, auth, proxy.Direct)
	if err != nil {
		return nil, fmt.Errorf("socks5 setup: %w", err)
	}
	return dialer.Dial("tcp", dst)
}

func dialHTTPConnect(proxyAddr, dst string) (net.Conn, error) {
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("connect to proxy: %w", err)
	}

	// Send CONNECT request
	authHeader := ""
	if proxyAuth != nil {
		cred := base64.StdEncoding.EncodeToString([]byte(proxyAuth.Username + ":" + proxyAuth.Password))
		authHeader = fmt.Sprintf("Proxy-Authorization: Basic %s\r\n", cred)
	}
	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", dst, dst, authHeader)
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, fmt.Errorf("CONNECT write: %w", err)
	}

	// Read response
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("CONNECT read response: %w", err)
	}

	// Expect "HTTP/1.1 200 ..."
	if !strings.Contains(line, "200") {
		conn.Close()
		return nil, fmt.Errorf("CONNECT failed: %s", strings.TrimSpace(line))
	}

	// Drain remaining headers
	for {
		line, err = br.ReadString('\n')
		if err != nil || strings.TrimSpace(line) == "" {
			break
		}
	}

	// If there's buffered data in br, wrap the connection
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, br: br}, nil
	}
	return conn, nil
}

// bufferedConn wraps a net.Conn with a bufio.Reader that may have buffered data.
type bufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) {
	return c.br.Read(b)
}

func relay(local, remote net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)

	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		io.Copy(dst, src)
		if tc, ok := dst.(interface{ CloseWrite() error }); ok {
			tc.CloseWrite()
		}
	}

	go pipe(remote, local)
	go pipe(local, remote)
	wg.Wait()
}
