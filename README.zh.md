# L4Tunnel (纯四层 TCP 端口反向代理工具)

[English](README.md) | 简体中文

本项目基于经典的 `frp v0.29.1` 进行深度裁剪与现代化改造，专注于最核心、最可靠的**纯四层（Layer 4）TCP 端口反向隧道**。

项目零第三方依赖、纯 Go 标准库实现，内置标准 TLS 加密、认证防御与端口 SNI 复用等能力，致力于打造一个极简、易审查、安全轻量的四层穿透工具。

---

## 适用场景

1. **HTTPS/TLS 多服务单端口复用与 HTTP 穿透**：可直接在 `l4ts` 同一端口上按 TLS SNI 复用多个内网 HTTPS/TLS 服务及本机站点，无需前置 Nginx；需要七层反代或统一证书管理时，也可按需搭配 Nginx/Caddy 使用。
2. **SSH 运维穿透**：映射跳板机 22 端口，外部可通过原生 SSH `ProxyJump` 命令无缝穿透访问内网网段。
3. **远程桌面与私有服务**：Windows RDP、MySQL、Redis 等原生 TCP 服务的单端口反向映射。

---

## 核心特性

- **纯四层 TCP 隧道**：聚焦轻量四层 TCP 转发，不引入七层 HTTP 代理引擎，减少解析漏洞与额外性能开销。
- **端口 SNI 复用与静态转发**：支持在同一端口按 TLS SNI 复用多个服务，并支持通过 `[forward.*]` 配置静态外部转发。
- **标准 TLS 传输与密码校验**：全链路强制使用标准 TLS 加密，支持自定义或自动生成自签证书，以及 `token` 接入密码校验。
- **服务健康检查**：支持在客户端侧对本地真实服务进行四层 TCP 连通性周期探测，服务异常时自动向服务端摘除，恢复后自动重新注册。

---

## 快速使用

### 1. 服务端配置与启动 (l4ts)

编写 `l4ts.ini`（完整选项见 [conf/l4ts.ini](conf/l4ts.ini)）：

```ini
[common]
bind_addr = 0.0.0.0
bind_port = 3007
# bind_sni = l4t.example.com        # 可选：控制面 SNI
token = your_secure_token
# log_level = info                  # 可选：默认 info
# proxy_bind_addr = 0.0.0.0         # 可选：默认同 bind_addr
# tls_cert_file = ./server.crt      # 可选：自定义 TLS 证书，未配则自动生成自签证书
# tls_key_file = ./server.key

# 可选：静态外部转发，支持多个 [forward.<名称>]
# [forward.web]
# bind_addr = 0.0.0.0
# bind_port = 443
# bind_sni = www.example.com
# target_addr = 127.0.0.1
# target_port = 8443
```

启动服务端：
```bash
./l4ts -c ./l4ts.ini
```

### 2. 客户端配置与启动 (l4tc / l4tc-gui)

编写 `l4tc.ini`（完整选项见 [conf/l4tc.ini](conf/l4tc.ini)）：

```ini
[common]
server_addr = x.x.x.x
server_port = 3007
# server_sni = l4t.example.com      # 可选：TLS 握手 SNI，留空跟随 server_addr
token = your_secure_token
# log_level = info                  # 可选：默认 info
# pool_count = 5                    # 可选：预建连接池数量，默认 1
# tls_verify = true                 # 可选：校验证书，默认 false

# 示例：映射本地 SSH 22 端口至公网 6000 端口
[ssh]
local_ip = 127.0.0.1
local_port = 22
remote_port = 6000

# 示例：映射本地 Web 服务并配置健康检查
[web]
local_ip = 127.0.0.1
local_port = 8080
remote_port = 8080
# remote_sni = app.example.com,*.app.example.com
health_check = true
```

- **命令行启动（`l4tc`）**：
  ```bash
  ./l4tc -c ./l4tc.ini
  ```
- **Windows 系统托盘（`l4tc-gui.exe`）**：
  将 `l4tc-gui.exe` 与 `l4tc.ini` 放在同一目录下双击即可后台运行，右键托盘图标可查看映射配置、启停服务或退出。

### 3. Docker 部署

服务端与客户端均提供了独立的轻量容器镜像（发布至 `ghcr.io` 与 Docker Hub），容器内统一约定配置文件路径为 `/etc/l4tunnel/`：

#### 服务端 (l4ts)
```bash
# 将宿主机配置目录挂载至容器 /etc/l4tunnel
docker run -d \
  --name l4ts \
  --restart always \
  --network host \
  -v /path/to/conf:/etc/l4tunnel \
  ghcr.io/eoasmxd/l4ts:latest
```

#### 客户端 (l4tc)
```bash
docker run -d \
  --name l4tc \
  --restart always \
  --network host \
  -v /path/to/conf:/etc/l4tunnel \
  ghcr.io/eoasmxd/l4tc:latest
```

---

## 最佳实践与集成指南

### 1. 内置端口 SNI 复用

**无需额外安装 Nginx**，直接在公网 `443` 端口上即可同时承载控制通道、多个内网 HTTPS/TLS 服务与本机站点。同一端口支持多个域名与至多一个无 SNI 兜底，先到先得。

1. **服务端 `l4ts.ini`**：监听 `443` 并指定 `bind_sni`，可选用 `[forward.*]` 将未匹配流量转给本机站点
   ```ini
   [common]
   bind_addr = 0.0.0.0
   bind_port = 443
   bind_sni = l4t.example.com
   token = your_secure_token

   # 可选：兜底转给本机 Web 服务
   [forward.web]
   target_addr = 127.0.0.1
   target_port = 8443
   ```
   留空 `bind_sni` 时控制面作为兜底，仍不影响客户端向 `443` 注册 `remote_sni`。

2. **客户端 `l4tc.ini`**：连接 `443`，通过 `remote_port = 443` + `remote_sni` 复用端口
   ```ini
   [common]
   server_addr = l4t.example.com
   server_port = 443
   # server_sni = l4t.example.com   # 通过 IP 或未注册域名连接时可显式指定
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

### 2. 结合 SSH 作为跳板机

只需在内网一台机器上运行 `l4tc` 映射其 22 端口，外部即可通过该机器作为**跳板机**直连内网所有服务器：

1. **客户端 `l4tc.ini`**：映射跳板机 SSH 端口
   ```ini
   [bastion-ssh]
   local_ip = 127.0.0.1
   local_port = 22
   remote_port = 6000
   ```
2. **外部管理机 `~/.ssh/config` 配置**：
   ```ssh-config
   # 定义外网访问的跳板机
   Host bastion
       HostName x.x.x.x
       Port 6000
       User root

   # 通过跳板机直连内网 192.168.1.x 网段的任何机器
   Host 192.168.1.*
       ProxyJump bastion
       User root
   ```
3. **使用体验**：
   终端直接执行 `ssh root@192.168.1.100`，SSH 会自动通过公网 6000 端口完成透明跳板转发，内网其他数十台服务器无需逐一配置穿透客户端。

### 3. 配合 Nginx 使用（可选）

- **复用已有 Nginx 的 443 端口**：`l4ts` 设为 `bind_addr = 127.0.0.1`、`bind_port = 3007`；Nginx `stream` 开启 `ssl_preread`，按域名透传至 `127.0.0.1:3007`；客户端连公网 `443` 即可。
- **反代托管内网 Web 服务**：客户端将内网 Web 映射到服务端端口，再由 Nginx 反向代理并统一管理证书；若所有代理均仅限本机 Nginx 访问，可将 `proxy_bind_addr` 设为 `127.0.0.1`，否则通过防火墙不对外放行该映射端口即可。

---

## 构建与编译

本项目采用纯 Go 标准库实现，零第三方依赖，可直接使用原生 `go` 命令编译或使用 `make`：

### 1. 原生 Go 编译（推荐，全平台通用）

```bash
# 编译客户端
go build -ldflags "-s -w" -o bin/l4tc ./cmd/l4tc

# 编译服务端
go build -ldflags "-s -w" -o bin/l4ts ./cmd/l4ts

# Windows 无控制台窗口托盘客户端
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "-s -w -H=windowsgui" -o bin/l4tc-gui.exe ./cmd/l4tc-gui
```
*(Windows 环境下可指定为 `bin/l4tc.exe` 与 `bin/l4ts.exe`)*

### 2. 使用 Makefile 编译

```bash
# 本地编译
make

# 编译 Windows 托盘客户端
make gui

# 全平台交叉编译与打包
make release
```

---

## 开源协议

本项目采用 [Apache License 2.0](LICENSE) 协议开源。
部分核心架构与设计衍生自 [fatedier/frp](https://github.com/fatedier/frp)（遵从 Apache License 2.0），详细版权及原作者声明参见 [NOTICE](NOTICE) 文件。
