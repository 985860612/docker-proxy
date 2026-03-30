# tunproxy

[中文](README.md) | English

A TUN-based transparent proxy tool. Once started, all system traffic (including Docker) is automatically routed through the proxy — no per-application configuration needed.

## How It Works

```
┌──────────────┐     ┌──────────────┐     ┌───────────────┐     ┌────────────┐
│  App/Docker  │────>│  TUN Device  │────>│  gVisor       │────>│  Upstream   │
│  (any app)   │     │  (tun0/utun) │     │  Userspace IP │     │  Proxy     │
└──────────────┘     └──────────────┘     └───────────────┘     └────────────┘
```

1. Creates a TUN virtual network interface and adds routing rules to intercept outbound traffic
2. Uses gVisor userspace network stack to parse TCP/UDP packets
3. **Fake-IP DNS**: Intercepts DNS queries, returns fake IPs, and records IP↔domain mappings
4. TCP connections to fake IPs are resolved back to domain names, then forwarded via HTTP CONNECT / SOCKS5 using the **domain name**
5. The proxy server routes by domain name, avoiding issues with direct IP connections
6. Routes and DNS are automatically restored on Ctrl+C or `tunproxy stop`

## Installation

### Prerequisites

- Go 1.22+
- Root privileges (required for TUN device and route table modification)
- A local HTTP or SOCKS5 proxy (e.g., Clash, V2Ray, Shadowsocks)

### Build from Source

```bash
git clone https://github.com/985860612/tunproxy.git
cd tunproxy
go mod tidy
go build -o tunproxy .
```

### Cross-Platform Build

```bash
bash build.sh
# Outputs in dist/: tunproxy-darwin-amd64, tunproxy-darwin-arm64, tunproxy-linux-amd64, tunproxy-linux-arm64
```

### Download Pre-built Binaries

Download from [GitHub Releases](https://github.com/985860612/tunproxy/releases).

## Usage

```bash
# Basic usage (HTTP proxy, global mode)
sudo ./tunproxy -proxy http://127.0.0.1:7897

# Split mode (recommended): only specified domains go through proxy
sudo ./tunproxy -proxy http://127.0.0.1:7897 \
  -domains docker.io,docker.com,gcr.io,ghcr.io

# SOCKS5 proxy
sudo ./tunproxy -proxy socks5://127.0.0.1:1080 -domains docker.io

# Use config file
sudo ./tunproxy -c config.yaml

# Daemon mode (run in background)
sudo ./tunproxy -d -proxy http://127.0.0.1:7897 -domains docker.io

# Verbose logging
sudo ./tunproxy -proxy http://127.0.0.1:7897 -domains docker.io -v

# Stop: Ctrl+C (foreground) or stop command (background)
sudo ./tunproxy stop
```

### Subcommands

| Command | Description |
|---------|-------------|
| `tunproxy stop` | Stop the background tunproxy (sends SIGTERM via PID file) |
| `tunproxy status` | Check if tunproxy is running |
| `tunproxy help` | Show detailed help |

### Options

| Flag | Default | Description |
|------|---------|-------------|
| `-proxy` | `http://127.0.0.1:1080` | Upstream proxy address (`http://` or `socks5://`) |
| `-domains` | _(empty=global)_ | Comma-separated domain suffixes to proxy |
| `-dns` | `8.8.8.8:53` | DNS server for non-proxied domain lookups |
| `-addr` | `198.18.0.1` | TUN device IP address |
| `-mtu` | `1500` | TUN device MTU |
| `-v` | `false` | Verbose logging (DNS queries, TCP connections) |
| `-d` | `false` | Run in background (daemon mode) |
| `-log` | `/tmp/tunproxy.log` | Log file path (used in daemon mode) |
| `-pid` | `/tmp/tunproxy.pid` | PID file path |
| `-username` | _(empty)_ | Proxy authentication username |
| `-password` | _(empty)_ | Proxy authentication password |
| `-c` | _(empty)_ | YAML config file path |

### Config File

Load settings from a YAML config file to avoid long command lines. CLI flags take priority over config file values.

```bash
# Start with config file
sudo ./tunproxy -c config.yaml

# CLI flags override config file values
sudo ./tunproxy -c config.yaml -proxy socks5://127.0.0.1:1080
```

Three ways to configure proxy authentication (highest to lowest priority):
1. CLI flags: `-username user -password pass`
2. Embedded in URL: `-proxy http://user:pass@host:port`
3. Config file: `username` / `password` fields

Example `config.yaml` (all fields are optional, unspecified fields use defaults):

```yaml
proxy: http://10.0.0.1:7897
# username: user
# password: pass
domains:
  - docker.io
  - docker.com
  - gcr.io
  - ghcr.io
  - k8s.io
  - nvcr.io
dns: 8.8.8.8:53
addr: 198.18.0.1
mtu: 1500
verbose: false
daemon: false
log: /tmp/tunproxy.log
pid: /tmp/tunproxy.pid
```

See `config.yaml.example` for a full example.

### Daemon Mode

Use `-d` to run in the background with logs written to a file:

```bash
# Start daemon
sudo ./tunproxy -d -proxy http://10.0.0.1:7897 \
  -domains docker.io,docker.com,gcr.io,ghcr.io

# Or via config file (set daemon: true in config.yaml)
sudo ./tunproxy -c config.yaml

# Check status
tunproxy status

# View logs
tail -f /tmp/tunproxy.log

# Stop
sudo tunproxy stop
```

### Split Mode vs Global Mode

| | Split Mode (`-domains`) | Global Mode (default) |
|---|---|---|
| Routing | Only 198.18.0.0/15 goes through TUN | All traffic goes through TUN |
| DNS | Matched domains return fake IP, others use real DNS | All domains return fake IP |
| System Impact | Minimal, other apps unaffected | All network traffic goes through proxy |
| Use Case | Only Docker/Google needs proxy | Full system proxy |

### Common Domain Lists

| Scenario | Domains |
|----------|---------|
| Docker | `docker.io,docker.com,gcr.io,ghcr.io,nvcr.io,k8s.io` |
| Google | `google.com,googleapis.com,googlevideo.com,gstatic.com` |
| GitHub | `github.com,githubusercontent.com,ghcr.io` |
| AI/ML | `huggingface.co,openai.com,anthropic.com` |

## Examples

### Docker Image Pull (split mode recommended)

```bash
# Terminal 1: proxy only Docker-related domains
sudo ./tunproxy -proxy http://10.0.0.1:7897 \
  -domains docker.io,docker.com,gcr.io,ghcr.io,k8s.io,nvcr.io

# Terminal 2: pull directly, no Docker proxy config needed
docker pull nginx:alpine
docker pull pytorch/pytorch:latest
```

Or use a config file:

```bash
sudo ./tunproxy -c config.yaml
```

## Platform Support

| Platform | Status | TUN Implementation | Route Management | DNS Interception |
|----------|--------|--------------------|------------------|------------------|
| Linux (x86_64/arm64) | Tested | /dev/net/tun | ip route | resolvectl |
| macOS (Intel/Apple Silicon) | Tested | wireguard/tun | route | ifconfig |

## Project Structure

```
├── main.go             # Entry point, flag parsing, subcommands, signal handling
├── config.go           # YAML config file loading
├── tun.go              # TUN device ↔ gVisor packet bridge
├── tun_darwin.go       # macOS: TUN creation and configuration (wireguard/tun)
├── tun_linux.go        # Linux: TUN creation and configuration (/dev/net/tun)
├── stack.go            # gVisor userspace TCP/IP stack, TCP/UDP interception
├── socks5.go           # SOCKS5 / HTTP CONNECT proxy client and data relay
├── dns.go              # DNS request handling, Fake-IP allocation
├── fakeip.go           # Fake-IP pool management and DNS response building
├── route_darwin.go     # macOS route table save/restore
├── route_linux.go      # Linux route table save/restore
├── build.sh            # Cross-platform build script
└── config.yaml.example # Example config file
```

## Technical Details

### Why Fake-IP?

When using real IPs for proxy connections, the proxy server (e.g., Clash) may route by IP rules and choose a direct connection, causing blocked sites to be unreachable. Fake-IP mode ensures the proxy receives **domain names**, enabling correct routing decisions.

### Route Hijacking Strategy

Two routes (`0.0.0.0/1` and `128.0.0.0/1`) are added pointing to the TUN device. These are more specific than the default route (`0.0.0.0/0`) and take priority, while preserving the original default route. On shutdown, only these two routes need to be removed to restore connectivity.

Host routes for the proxy server and DNS server IPs are added via the original gateway to prevent routing loops.

## Notes

- Must run as root
- If abnormal exit (e.g., SIGKILL) leaves routes broken, manually clean up:
  ```bash
  # Linux
  sudo ip route del 0.0.0.0/1
  sudo ip route del 128.0.0.0/1
  sudo resolvectl revert tun0

  # macOS
  sudo route delete -net 0.0.0.0/1
  sudo route delete -net 128.0.0.0/1
  ```
- Non-DNS UDP traffic is currently not proxied (will be dropped)
