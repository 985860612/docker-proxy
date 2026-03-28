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
)

// proxyDomains holds the list of domain suffixes to proxy.
var proxyDomains []string

func main() {
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: tunproxy [options]\n")
		fmt.Fprintf(os.Stderr, "       tunproxy stop        stop background tunproxy\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	// Handle "stop" subcommand
	if flag.NArg() > 0 && flag.Arg(0) == "stop" {
		stopDaemon()
		return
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

	if len(proxyDomains) > 0 {
		log.Printf("[init] proxy=%s (%s) mode=split domains=[%s]", proxyAddr, proxyType, strings.Join(proxyDomains, ", "))
	} else {
		log.Printf("[init] proxy=%s (%s) mode=global", proxyAddr, proxyType)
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
