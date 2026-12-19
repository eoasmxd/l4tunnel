# L4Tunnel (Pure Layer-4 TCP Reverse Proxy)

English | [简体中文](README.zh.md)

L4Tunnel is deeply customized and modernized from the classic `frp v0.29.1`, focusing strictly on the most essential and reliable **Layer-4 (TCP) reverse port tunneling**.

Built purely with the Go standard library and zero third-party dependencies, L4Tunnel provides built-in TLS encryption, authentication, and port SNI multiplexing in a minimalist, auditable, and lightweight Layer-4 tunneling tool.

---

## Use Cases

1. **HTTPS/TLS Multi-Service Port Multiplexing & HTTP Forwarding**: Multiplex multiple internal HTTPS/TLS services and local sites on a single `l4ts` port via TLS SNI without Nginx; optionally pair with Nginx/Caddy when Layer-7 reverse proxying or centralized certificate management is needed.
2. **SSH Bastion**: Forward internal SSH port 22, accessible via native SSH `ProxyJump`.
3. **Remote Desktop & Private Services**: Direct mapping for Windows RDP, database ports, etc.

---

## Key Features

- **Pure Layer-4 TCP**: Focused on lightweight Layer-4 TCP forwarding without embedding a Layer-7 HTTP proxy engine, reducing parser attack surface and overhead.
- **Port SNI Multiplexing & Static Forwarding**: Multiplex multiple services on the same port by TLS SNI, with optional static `[forward.*]` rules.
- **Standard TLS & Auth**: Mandatory standard TLS transport supporting custom or auto-generated self-signed certificates, plus optional `token` authentication.
- **Service Health Check**: Client-side Layer-4 TCP health checks with automatic recovery and deregistration.

---

## Quick Start

### 1. Server (l4ts)

`l4ts.ini` (see [conf/l4ts.ini](conf/l4ts.ini) for all options):
```ini
[common]
bind_addr = 0.0.0.0
bind_port = 3007
# bind_sni = l4t.example.com        # Optional: control-plane SNI
token = your_secure_token
# log_level = info                  # Optional: default info
# proxy_bind_addr = 0.0.0.0         # Optional: defaults to bind_addr
# tls_cert_file = ./server.crt      # Optional: custom TLS cert; auto-generates self-signed if unset
# tls_key_file = ./server.key

# Optional: static external forwarding, multiple [forward.<name>] supported
# [forward.web]
# bind_addr = 0.0.0.0
# bind_port = 443
# bind_sni = www.example.com
# target_addr = 127.0.0.1
# target_port = 8443
```

Run:
```bash
./l4ts -c ./l4ts.ini
```

### 2. Client (`l4tc` / `l4tc-gui`)

`l4tc.ini` (see [conf/l4tc.ini](conf/l4tc.ini) for all options):
```ini
[common]
server_addr = x.x.x.x
server_port = 3007
# server_sni = l4t.example.com      # Optional: TLS SNI, defaults to server_addr
token = your_secure_token
# log_level = info                  # Optional: default info
# pool_count = 5                    # Optional: pool size, default 1
# tls_verify = true                 # Optional: verify server cert, default false

[ssh]
local_ip = 127.0.0.1
local_port = 22
remote_port = 6000

# Optional: multiplex remote_port by SNI and enable health check
# [web]
# local_ip = 127.0.0.1
# local_port = 8080
# remote_port = 8080
# remote_sni = app.example.com,*.app.example.com
# health_check = true
```

- **Client (CLI)**:
  ```bash
  ./l4tc -c ./l4tc.ini
  ```
- **Windows System Tray (`l4tc-gui.exe`)**:
  Place `l4tc-gui.exe` alongside `l4tc.ini` and double-click to run silently in the system tray. Right-click the tray icon to view configured proxies, start/stop the tunnel, or quit.

### 3. Docker Deployment

Separate lightweight images are provided for server and client (published to `ghcr.io` and Docker Hub). The default config directory inside containers is `/etc/l4tunnel/`:

#### Server (l4ts)
```bash
# Mount host config directory to container /etc/l4tunnel
docker run -d \
  --name l4ts \
  --restart always \
  --network host \
  -v /path/to/conf:/etc/l4tunnel \
  ghcr.io/eoasmxd/l4ts:latest
```

#### Client (l4tc)
```bash
docker run -d \
  --name l4tc \
  --restart always \
  --network host \
  -v /path/to/conf:/etc/l4tunnel \
  ghcr.io/eoasmxd/l4tc:latest
```

---

## Best Practices & Integration Guide

### 1. Built-in Port SNI Multiplexing

**Without Nginx**, a single public port `443` can serve the control channel, multiple internal HTTPS/TLS services, and local sites. Each port supports multiple hostnames and at most one non-SNI fallback, first-come, first-served.

1. **Server `l4ts.ini`**: Listen on `443` with `bind_sni`, and optionally forward unmatched traffic to a local site
   ```ini
   [common]
   bind_addr = 0.0.0.0
   bind_port = 443
   bind_sni = l4t.example.com
   token = your_secure_token

   # Optional: fallback to a local web server
   [forward.web]
   target_addr = 127.0.0.1
   target_port = 8443
   ```
   When `bind_sni` is omitted, the control plane acts as the fallback; clients can still register `remote_sni` proxies on `443`.

2. **Client `l4tc.ini`**: Connect to `443` and multiplex via `remote_port = 443` + `remote_sni`
   ```ini
   [common]
   server_addr = l4t.example.com
   server_port = 443
   # server_sni = l4t.example.com   # Optional when connecting by IP or an unregistered hostname
   token = your_secure_token

   [nas]
   local_ip = 192.168.1.10
   local_port = 5001
   remote_port = 443
   remote_sni = nas.example.com

   [ha]
   local_ip = 192.168.1.20
   local_port = 8123
   remote_port = 443
   remote_sni = ha.example.com,*.home.example.com
   ```

### 2. SSH Bastion Host

Only one internal machine needs to expose port 22 via `l4tc` to act as a **bastion host**:

1. **Client `l4tc.ini`**:
   ```ini
   [bastion-ssh]
   local_ip = 127.0.0.1
   local_port = 22
   remote_port = 6000
   ```
2. **Local Machine `~/.ssh/config`**:
   ```ssh-config
   # The external bastion host
   Host bastion
       HostName x.x.x.x
       Port 6000
       User root

   # Jump through bastion to any 192.168.1.x machine
   Host 192.168.1.*
       ProxyJump bastion
       User root
   ```
3. **Usage**:
   Simply run `ssh root@192.168.1.100`. SSH will automatically and transparently jump through port 6000 without requiring L4Tunnel on every internal server.

### 3. Using with Nginx (Optional)

- **Share an existing Nginx-managed port 443**: Set `bind_addr = 127.0.0.1` and `bind_port = 3007` in `l4ts.ini`, enable `ssl_preread` in Nginx `stream` to forward your tunnel hostname to `127.0.0.1:3007`, and point clients to public `443`.
- **Reverse-proxy internal web services**: Map internal web services to server ports and let Nginx reverse-proxy them with centralized TLS management; set `proxy_bind_addr = 127.0.0.1` only if all proxies are meant for local Nginx access, otherwise keep those ports closed in the firewall.

---

## Build

Pure Go standard library implementation with zero third-party dependencies. You can build directly with standard `go` toolchain or using `make`:

### 1. Direct Go Build (Recommended, Cross-Platform)

```bash
# Build client
go build -ldflags "-s -w" -o bin/l4tc ./cmd/l4tc

# Build server
go build -ldflags "-s -w" -o bin/l4ts ./cmd/l4ts

# Windows windowless system tray client
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "-s -w -H=windowsgui" -o bin/l4tc-gui.exe ./cmd/l4tc-gui
```
*(On Windows, you can output as `bin/l4tc.exe` and `bin/l4ts.exe`)*

### 2. Using Makefile

```bash
# Local build
make

# Build Windows system tray client
make gui

# Cross-compile and package for all platforms
make release
```

---

## License

L4Tunnel is licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE) for details.

This project is a customized, minimalist Layer-4 refactoring based on [frp](https://github.com/fatedier/frp) by fatedier.

