# tunproxy

[English](README_EN.md) | 中文

基于 TUN 虚拟网卡的全局透明代理工具。启动后系统所有流量（包括 Docker）自动走代理，无需为每个应用单独配置。

## 原理

```
┌──────────────┐     ┌──────────────┐     ┌───────────────┐     ┌────────────┐
│  App/Docker  │────>│  TUN 虚拟网卡 │────>│  gVisor       │────>│  上游代理   │
│  (任意程序)   │     │  (tun0/utun)  │     │  用户态TCP/IP  │     │  HTTP/SOCKS5│
└──────────────┘     └──────────────┘     └───────────────┘     └────────────┘
```

1. 创建 TUN 虚拟网卡，添加路由规则劫持所有出站流量
2. 使用 gVisor 用户态网络栈解析 TCP/UDP 包
3. **Fake-IP DNS**：拦截 DNS 查询，返回假 IP 并记录 IP↔域名映射
4. TCP 连接到假 IP 时反查域名，用**域名**发起 HTTP CONNECT / SOCKS5 连接
5. 代理服务器按域名规则选择线路，避免 IP 直连被拦截
6. Ctrl+C 或 `tunproxy stop` 停止时自动恢复路由表和 DNS 配置

## 安装

### 前置条件

- Go 1.22+
- root 权限（创建 TUN 设备和修改路由表）
- 本地已有 HTTP 或 SOCKS5 代理（如 Clash、V2Ray、Shadowsocks 等）

### 编译

```bash
git clone git@codeup.aliyun.com:psfintech/tools/docker-proxy.git
cd docker-proxy
go mod tidy
go build -o tunproxy .
```

### 多平台编译

```bash
bash build.sh
# 产物在 dist/ 目录：tunproxy-darwin-amd64, tunproxy-darwin-arm64, tunproxy-linux-amd64, tunproxy-linux-arm64
```

## 使用

```bash
# 基本用法（HTTP 代理，全局模式）
sudo ./tunproxy -proxy http://127.0.0.1:7897

# 分流模式（推荐）：只有指定域名走代理，其他流量不受影响
sudo ./tunproxy -proxy http://127.0.0.1:7897 \
  -domains docker.io,docker.com,gcr.io,ghcr.io

# SOCKS5 代理
sudo ./tunproxy -proxy socks5://127.0.0.1:1080 -domains docker.io

# 使用配置文件
sudo ./tunproxy -c config.yaml

# 后台运行（守护进程模式）
sudo ./tunproxy -d -proxy http://127.0.0.1:7897 -domains docker.io

# 详细日志
sudo ./tunproxy -proxy http://127.0.0.1:7897 -domains docker.io -v

# 停止：Ctrl+C（前台）或使用 stop 命令（后台）
sudo ./tunproxy stop
```

### 子命令

| 命令 | 说明 |
|------|------|
| `tunproxy stop` | 停止后台运行的 tunproxy（读取 PID 文件发送 SIGTERM） |
| `tunproxy status` | 查看 tunproxy 是否在运行 |
| `tunproxy help` | 显示详细帮助信息 |

### 参数说明

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `-proxy` | `http://127.0.0.1:1080` | 上游代理地址，支持 `http://` 和 `socks5://` |
| `-domains` | _(空=全局)_ | 逗号分隔的域名后缀，只有匹配的域名走代理 |
| `-dns` | `8.8.8.8:53` | DNS 服务器，用于非代理域名的真实解析 |
| `-addr` | `198.18.0.1` | TUN 设备 IP 地址 |
| `-mtu` | `1500` | TUN 设备 MTU |
| `-v` | `false` | 启用详细日志（DNS 查询、TCP 连接） |
| `-d` | `false` | 后台运行（守护进程模式） |
| `-log` | `/tmp/tunproxy.log` | 日志文件路径（守护进程模式使用） |
| `-pid` | `/tmp/tunproxy.pid` | PID 文件路径 |
| `-username` | _(空)_ | 代理认证用户名 |
| `-password` | _(空)_ | 代理认证密码 |
| `-c` | _(空)_ | YAML 配置文件路径 |

### 配置文件

支持通过 YAML 配置文件加载参数，避免每次输入长命令行。CLI 参数优先级高于配置文件。

```bash
# 使用配置文件启动
sudo ./tunproxy -c config.yaml

# CLI 参数可覆盖配置文件中的值
sudo ./tunproxy -c config.yaml -proxy socks5://127.0.0.1:1080
```

认证方式有三种（优先级从高到低）：
1. CLI 参数：`-username user -password pass`
2. 写在 URL 中：`-proxy http://user:pass@host:port`
3. 配置文件：`username` / `password` 字段

示例 `config.yaml`（所有字段均为可选，未指定的使用默认值）：

```yaml
proxy: http://10.105.15.198:7897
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

参见 `config.yaml.example` 获取完整示例。

### 守护进程模式

使用 `-d` 参数可在后台运行，日志写入文件：

```bash
# 启动后台进程
sudo ./tunproxy -d -proxy http://10.0.0.1:7897 \
  -domains docker.io,docker.com,gcr.io,ghcr.io

# 或通过配置文件（config.yaml 中设置 daemon: true）
sudo ./tunproxy -c config.yaml

# 查看状态
tunproxy status

# 查看日志
tail -f /tmp/tunproxy.log

# 停止
sudo tunproxy stop
```

### 分流模式 vs 全局模式

| | 分流模式 (`-domains`) | 全局模式（默认） |
|---|---|---|
| 路由 | 只有 198.18.0.0/15 走 TUN | 所有流量走 TUN |
| DNS | 匹配域名返回 fake IP，其他走真实 DNS | 所有域名返回 fake IP |
| 系统影响 | 极小，不影响其他应用 | 所有网络流量经过代理 |
| 适用场景 | 只需 Docker/Google 走代理 | 需要全局翻墙 |

### 常用域名列表

| 场景 | 域名 |
|------|------|
| Docker | `docker.io,docker.com,gcr.io,ghcr.io,nvcr.io,k8s.io` |
| Google | `google.com,googleapis.com,googlevideo.com,gstatic.com` |
| GitHub | `github.com,githubusercontent.com,ghcr.io` |
| AI/ML | `huggingface.co,openai.com,anthropic.com` |

## 典型场景

### Docker 拉取镜像（推荐用分流模式）

```bash
# 终端 1：只代理 Docker 相关域名
sudo ./tunproxy -proxy http://10.105.15.198:7897 \
  -domains docker.io,docker.com,gcr.io,ghcr.io,k8s.io,nvcr.io

# 终端 2：直接拉取，无需配置 Docker
docker pull nginx:alpine
docker pull pytorch/pytorch:latest
```

或使用配置文件：

```bash
sudo ./tunproxy -c config.yaml
```

## 平台支持

| 平台 | 状态 | TUN 实现 | 路由管理 | DNS 劫持 |
|------|------|----------|----------|----------|
| Linux (x86_64/arm64) | 已测试 | /dev/net/tun | ip route | resolvectl |
| macOS (Intel/Apple Silicon) | 已测试 | wireguard/tun | route | ifconfig |

## 项目结构

```
├── main.go            # 入口，参数解析，子命令，信号处理
├── config.go          # YAML 配置文件加载
├── tun.go             # TUN 设备与 gVisor 之间的数据桥接
├── tun_darwin.go      # macOS: TUN 创建和配置 (wireguard/tun)
├── tun_linux.go       # Linux: TUN 创建和配置 (/dev/net/tun)
├── stack.go           # gVisor 用户态 TCP/IP 栈，TCP/UDP 拦截
├── socks5.go          # SOCKS5 / HTTP CONNECT 代理客户端和数据中继
├── dns.go             # DNS 请求处理，Fake-IP 分配
├── fakeip.go          # Fake-IP 池管理和 DNS 响应构建
├── route_darwin.go    # macOS 路由表保存/恢复
├── route_linux.go     # Linux 路由表保存/恢复
├── build.sh           # 多平台编译脚本
└── config.yaml.example # 配置文件示例
```

## 工作机制详解

### 为什么需要 Fake-IP？

直接用真实 IP 发起代理连接时，代理服务器（Clash 等）可能按 IP 规则走直连，导致被墙的站点连不上。Fake-IP 模式确保代理收到的是**域名**，从而按域名规则选择正确的出海线路。

### 路由劫持策略

添加 `0.0.0.0/1` 和 `128.0.0.0/1` 两条路由指向 TUN 设备。这两条路由比默认路由 `0.0.0.0/0` 更精确，会优先匹配，同时不会删除原始默认路由，停止时只需删除这两条即可恢复。

代理服务器和 DNS 服务器的 IP 会添加 host route 走原始网关，避免环路。

## 注意事项

- 必须以 root 权限运行
- 如果异常退出（如 SIGKILL）导致路由未恢复，手动执行：
  ```bash
  # Linux
  sudo ip route del 0.0.0.0/1
  sudo ip route del 128.0.0.0/1
  sudo resolvectl revert tun0

  # macOS
  sudo route delete -net 0.0.0.0/1
  sudo route delete -net 128.0.0.0/1
  ```
- 非 DNS 的 UDP 流量目前不支持代理转发（会被丢弃）
