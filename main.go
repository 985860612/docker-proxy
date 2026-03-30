package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
)

var (
	flagProxy   = flag.String("proxy", "http://127.0.0.1:1080", "upstream proxy address (http://host:port or socks5://host:port)")
	flagDomains = flag.String("domains", "", "comma-separated domain suffixes to proxy (e.g. docker.io,google.com). empty = proxy all")
	flagDNS     = flag.String("dns", "8.8.8.8:53", "DNS server address for non-proxied domains")
	flagTunAddr = flag.String("addr", "198.18.0.1", "TUN device IP address")
	flagMTU     = flag.Int("mtu", 1500, "TUN device MTU")
	flagVerbose = flag.Bool("v", false, "verbose logging")
	flagDaemon  = flag.Bool("d", false, "run in background (daemon mode)")
	flagLogFile = flag.String("log", "/tmp/tunproxy.log", "log file path (used in daemon mode)")
	flagPidFile = flag.String("pid", "/tmp/tunproxy.pid", "PID file path")
	flagConfig   = flag.String("c", "", "config file path (YAML)")
	flagUsername = flag.String("username", "", "proxy authentication username")
	flagPassword = flag.String("password", "", "proxy authentication password")
)

// proxyDomains holds the list of domain suffixes to proxy.
var proxyDomains []string

func main() {
	flag.Usage = printUsage
	flag.Parse()

	// Load config file if specified
	if *flagConfig != "" {
		if err := loadConfig(*flagConfig); err != nil {
			fmt.Fprintf(os.Stderr, "error: load config: %v\n", err)
			os.Exit(1)
		}
	}

	// Handle subcommands
	if flag.NArg() > 0 {
		switch flag.Arg(0) {
		case "stop":
			stopDaemon()
			return
		case "status":
			showStatus()
			return
		case "help":
			printHelp()
			return
		}
	}

	if os.Getuid() != 0 {
		fmt.Fprintln(os.Stderr, "error: must run as root (use sudo)")
		os.Exit(1)
	}

	// Daemon mode: re-exec self in background
	if *flagDaemon {
		daemonize()
		return
	}

	// Setup logging
	setupLogging()

	// Parse domain rules
	if *flagDomains != "" {
		for _, d := range strings.Split(*flagDomains, ",") {
			d = strings.TrimSpace(strings.ToLower(d))
			if d != "" {
				proxyDomains = append(proxyDomains, d)
			}
		}
	}

	proxyType, proxyAddr := parseProxyURL(*flagProxy)

	// Apply auth from CLI flags (overrides URL-embedded credentials)
	if *flagUsername != "" {
		proxyAuth = &ProxyAuth{Username: *flagUsername, Password: *flagPassword}
	}

	authInfo := ""
	if proxyAuth != nil {
		authInfo = fmt.Sprintf(" auth=%s", proxyAuth.Username)
	}
	if len(proxyDomains) > 0 {
		log.Printf("[init] proxy=%s (%s)%s mode=split domains=[%s]", proxyAddr, proxyType, authInfo, strings.Join(proxyDomains, ", "))
	} else {
		log.Printf("[init] proxy=%s (%s)%s mode=global", proxyAddr, proxyType, authInfo)
	}

	// Step 1: Save current routes
	if err := saveRoutes(); err != nil {
		log.Fatalf("[init] failed to save routes: %v", err)
	}
	log.Printf("[init] gateway=%s iface=%s", savedGateway, savedInterface)

	// Step 2: Create TUN device
	dev, tunName, err := createTUN(*flagMTU)
	if err != nil {
		log.Fatalf("[init] failed to create TUN: %v", err)
	}
	defer dev.Close()

	// Step 3: Configure TUN interface IP
	if err := configureTUN(tunName, *flagTunAddr); err != nil {
		log.Fatalf("[init] failed to configure TUN: %v", err)
	}
	log.Printf("[init] TUN device=%s addr=%s", tunName, *flagTunAddr)

	// Step 4: Create gVisor network stack
	s, ep, err := createStack(dev, *flagTunAddr, *flagMTU, proxyType, proxyAddr, *flagDNS)
	if err != nil {
		log.Fatalf("[init] failed to create stack: %v", err)
	}
	defer s.Close()

	// Step 5: Start TUN <-> Stack packet bridge
	ctx := startBridge(dev, ep, *flagMTU)

	// Step 6: Setup routes
	if err := setupRoutes(tunName, proxyAddr, *flagDNS); err != nil {
		restoreRoutes(proxyAddr, *flagDNS)
		log.Fatalf("[init] failed to setup routes: %v", err)
	}

	// Write PID file
	writePidFile(*flagPidFile)

	if len(proxyDomains) > 0 {
		log.Printf("[ready] only matched domains go through proxy")
	} else {
		log.Printf("[ready] all traffic goes through proxy")
	}

	// Wait for signal
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig

	log.Println("[stop] shutting down...")
	ctx()
	restoreRoutes(proxyAddr, *flagDNS)
	os.Remove(*flagPidFile)
	log.Println("[stop] routes restored, bye")
}

// shouldProxy checks if a domain should be proxied.
func shouldProxy(domain string) bool {
	if len(proxyDomains) == 0 {
		return true
	}
	domain = strings.ToLower(domain)
	for _, suffix := range proxyDomains {
		if domain == suffix || strings.HasSuffix(domain, "."+suffix) {
			return true
		}
	}
	return false
}

// setupLogging configures log output format.
func setupLogging() {
	log.SetFlags(log.Ltime)
	// If TUNPROXY_LOGFILE env is set (by daemonize), write to file
	if logPath := os.Getenv("TUNPROXY_LOGFILE"); logPath != "" {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			log.Fatalf("cannot open log file %s: %v", logPath, err)
		}
		log.SetOutput(f)
	}
}

// daemonize re-execs the current process in background without -d flag.
func daemonize() {
	// Build args without -d
	args := []string{}
	for _, arg := range os.Args[1:] {
		if arg == "-d" || arg == "--d" {
			continue
		}
		args = append(args, arg)
	}

	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "TUNPROXY_LOGFILE="+*flagLogFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start daemon: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("tunproxy started in background (pid=%d)\n", cmd.Process.Pid)
	fmt.Printf("  log: %s\n", *flagLogFile)
	fmt.Printf("  pid: %s\n", *flagPidFile)
	fmt.Printf("  stop: sudo tunproxy stop\n")
}

// writePidFile writes the current PID to a file.
func writePidFile(path string) {
	os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0644)
}

// stopDaemon reads the PID file and sends SIGTERM.
func stopDaemon() {
	pidFile := *flagPidFile
	data, err := os.ReadFile(pidFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot read pid file %s: %v\n", pidFile, err)
		fmt.Fprintln(os.Stderr, "tunproxy may not be running")
		os.Exit(1)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid pid in %s: %v\n", pidFile, err)
		os.Exit(1)
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		fmt.Fprintf(os.Stderr, "process %d not found: %v\n", pid, err)
		os.Remove(pidFile)
		os.Exit(1)
	}

	if err := proc.Signal(syscall.SIGTERM); err != nil {
		fmt.Fprintf(os.Stderr, "failed to stop pid %d: %v\n", pid, err)
		os.Exit(1)
	}

	fmt.Printf("tunproxy stopped (pid=%d)\n", pid)
	os.Remove(pidFile)
}

// showStatus prints whether tunproxy is running.
func showStatus() {
	pidFile := *flagPidFile
	data, err := os.ReadFile(pidFile)
	if err != nil {
		fmt.Println("tunproxy is not running")
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		fmt.Println("tunproxy is not running (invalid pid file)")
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil || proc.Signal(syscall.Signal(0)) != nil {
		fmt.Println("tunproxy is not running (stale pid file)")
		os.Remove(pidFile)
		return
	}
	fmt.Printf("tunproxy is running (pid=%d)\n", pid)
	fmt.Printf("  log: %s\n", *flagLogFile)
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `tunproxy - TUN-based transparent proxy

Usage:
  sudo tunproxy [options]         start proxy
  sudo tunproxy -c config.yaml   start with config file
  sudo tunproxy stop              stop background proxy
  tunproxy status                 check if proxy is running
  tunproxy help                   show detailed help

Options:
`)
	flag.PrintDefaults()
}

func printHelp() {
	fmt.Print(`tunproxy - TUN-based transparent proxy tool

  Create a TUN virtual network interface to transparently proxy traffic
  through HTTP CONNECT or SOCKS5 upstream proxy. Uses Fake-IP DNS to
  ensure proxy servers route by domain name, not by IP address.

USAGE

  sudo tunproxy [options]
  sudo tunproxy stop
  tunproxy status
  tunproxy help

COMMANDS

  stop      Stop background tunproxy (reads PID from -pid file)
  status    Check if tunproxy is running
  help      Show this help message

OPTIONS

  -proxy <url>        Upstream proxy address
                      Supports http:// and socks5:// schemes
                      Default: http://127.0.0.1:1080

  -domains <list>     Comma-separated domain suffixes to proxy
                      Only matched domains go through proxy, others direct
                      Empty = proxy all traffic (global mode)

  -d                  Run in background (daemon mode)
                      Logs written to -log file, PID saved to -pid file

  -dns <addr>         DNS server for real lookups (non-proxied domains)
                      Default: 8.8.8.8:53

  -log <path>         Log file path (used in daemon mode)
                      Default: /tmp/tunproxy.log

  -pid <path>         PID file path
                      Default: /tmp/tunproxy.pid

  -addr <ip>          TUN device IP address
                      Default: 198.18.0.1

  -mtu <size>         TUN device MTU
                      Default: 1500

  -v                  Verbose logging (show DNS queries, TCP connections)

  -username <user>    Proxy authentication username
  -password <pass>    Proxy authentication password
                      Also supports: -proxy http://user:pass@host:port

  -c <path>           Load configuration from YAML file
                      CLI flags override config file values

CONFIG FILE

  Use -c to load settings from a YAML file. CLI flags take priority
  over config file values. Example config.yaml:

    proxy: http://10.0.0.1:7897
    username: user
    password: pass
    domains:
      - docker.io
      - docker.com
      - gcr.io
      - ghcr.io
    dns: 8.8.8.8:53
    addr: 198.18.0.1
    mtu: 1500
    verbose: false
    daemon: false
    log: /tmp/tunproxy.log
    pid: /tmp/tunproxy.pid

  Usage:
    sudo tunproxy -c config.yaml
    sudo tunproxy -c config.yaml -proxy socks5://127.0.0.1:1080  # override proxy

EXAMPLES

  # Proxy only Docker traffic (recommended, minimal system impact)
  sudo tunproxy -proxy http://10.0.0.1:7897 \
    -domains docker.io,docker.com,gcr.io,ghcr.io,nvcr.io,k8s.io

  # Proxy Docker + Google
  sudo tunproxy -proxy http://10.0.0.1:7897 \
    -domains docker.io,docker.com,google.com,googleapis.com,ghcr.io

  # Global proxy (all traffic)
  sudo tunproxy -proxy socks5://127.0.0.1:1080

  # Background mode
  sudo tunproxy -d -proxy http://10.0.0.1:7897 -domains docker.io
  sudo tunproxy stop

  # Check status
  tunproxy status

  # Verbose mode for debugging
  sudo tunproxy -proxy http://10.0.0.1:7897 -domains docker.io -v

HOW IT WORKS

  1. Creates a TUN virtual network interface (tun0/utun)
  2. Redirects system DNS to TUN via resolvectl (Linux) or scutil (macOS)
  3. DNS queries for matched domains return Fake IPs (198.18.0.0/15)
     DNS queries for other domains are forwarded to real DNS server
  4. TCP connections to Fake IPs are translated back to domain names
     and forwarded through the upstream proxy using the domain name
  5. Routes are automatically restored on Ctrl+C or 'tunproxy stop'

  Split mode (-domains): only Fake IP range routes through TUN
  Global mode (default):  all traffic routes through TUN

COMMON DOMAIN LISTS

  Docker:     docker.io,docker.com,gcr.io,ghcr.io,nvcr.io,k8s.io
  Google:     google.com,googleapis.com,googlevideo.com,gstatic.com
  GitHub:     github.com,githubusercontent.com,ghcr.io
  AI/ML:      huggingface.co,openai.com,anthropic.com

TROUBLESHOOTING

  If tunproxy exits abnormally (e.g. SIGKILL), routes may be left broken.
  Manual cleanup:

    # Linux
    sudo ip route del 0.0.0.0/1 2>/dev/null
    sudo ip route del 128.0.0.0/1 2>/dev/null
    sudo resolvectl revert tun0 2>/dev/null

    # macOS
    sudo route delete -net 0.0.0.0/1 2>/dev/null
    sudo route delete -net 128.0.0.0/1 2>/dev/null

PLATFORM SUPPORT

  Linux   (x86_64, arm64)    tested
  macOS   (Intel, Apple Silicon)  tested
`)
}
