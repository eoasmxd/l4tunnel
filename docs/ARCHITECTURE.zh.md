# L4Tunnel 架构与协议说明

[English](ARCHITECTURE.md) | 简体中文 · [返回项目主页](../README.zh.md)

本文介绍 L4Tunnel 的整体分层、核心运行机制与通信协议。项目基于纯 Go 标准库实现，无第三方依赖，提供四层 TCP 内网穿透、TLS 加密认证及服务端统一端口 SNI 复用能力。

---

## 一、整体分层与模块划分

```mermaid
flowchart TD
    subgraph Entry["入口层 · cmd"]
        l4tc["cmd/l4tc: 客户端 CLI"]
        l4tc_gui["cmd/l4tc-gui: Windows 托盘客户端"]
        l4ts["cmd/l4ts: 服务端 CLI"]
    end

    subgraph Client["客户端核心 · client"]
        c_svc["会话管理与断线重连"]
        c_ctl["控制信令、心跳与工作连接"]
        c_pxy["代理状态机、健康检查与转发"]
    end

    subgraph Server["服务端核心 · server"]
        s_svc["服务入口、鉴权与静态转发"]
        s_mux["统一端口 SNI 复用层"]
        s_ctl["会话管理与工作连接池"]
        s_pxy["代理路由与流量转发"]
    end

    subgraph Shared["基础层 · config / msg / utils"]
        cfg["config: INI 解析与配置/SNI 校验"]
        msg["msg: 协议信令与二进制帧编解码"]
        util["utils: TLS、SNI 预读、双向转发、认证与日志"]
    end

    l4tc --> c_svc
    l4tc_gui --> c_svc
    c_svc --> c_ctl --> c_pxy

    l4ts --> s_svc --> s_mux
    s_svc --> s_ctl --> s_pxy --> s_mux

    Entry --> Shared
    Client --> Shared
    Server --> Shared
```

项目采用单层扁平包结构，上述 6 个顶层模块间的依赖保持单向无环：

### 包依赖关系

```mermaid
flowchart LR
    cmd_c["cmd/l4tc"] --> client
    cmd_c --> config
    cmd_c --> utils

    cmd_gui["cmd/l4tc-gui"] --> client
    cmd_gui --> config
    cmd_gui --> utils

    cmd_s["cmd/l4ts"] --> server
    cmd_s --> config
    cmd_s --> utils

    client --> config
    client --> msg
    client --> utils

    server --> config
    server --> msg
    server --> utils

    config --> msg
```

---

## 二、核心运行机制

### 1. 统一端口 SNI 复用与路由模型

服务端以 `addr:port` 为单元维护统一端口复用器，所有监听端口（含服务端控制端口 `bind_port`）遵循同一套规则：

- **槽位模型**：每个端口包含多个**命名 SNI 槽位**（支持精确域名与单级泛域名 `*.example.com`）与至多一个**无 SNI 兜底槽位**，遵循**先到先得**原则；多域名注册采用全量预检、原子生效。
- **匹配优先级**：`精确 SNI` > `单级泛域名 SNI` > `无 SNI 兜底槽位` > 关闭连接。
- **三类流量同构**：
  - **服务端控制面**：配置 `bind_sni` 时占据对应命名槽位，留空时占据控制端口的兜底槽位；
  - **静态外部转发**：启动时固定注册到对应端口，路由冲突则启动报错并退出；命中后回放预读字节并双向透传；
  - **客户端动态代理**：运行时按 `remote_port` 与可选 `remote_sni` 动态注册，可与控制端口或其他客户端共享同一端口。
- **预读与快路径**：端口无命名 SNI 时跳过预读直通兜底；存在命名 SNI 时非破坏性预读首包识别 TLS ClientHello SNI，遇非 TLS 流量、超时或预读回退时将已读字节交由兜底槽位处理。
- **生命周期回收**：仅挂载动态代理的非固定端口，在全部活跃路由注销后自动关闭监听并释放端口。

### 2. 会话建立、连接池与健康检查

```mermaid
sequenceDiagram
    participant C as "客户端"
    participant M as "端口复用层"
    participant S as "服务端控制面"

    S->>M: "启动时加载或生成 TLS 证书，注册控制面与静态转发路由"
    C->>M: "按 server_sni 或回退 server_addr 发起 TLS 连接"
    M->>S: "按 SNI 或兜底路由命中控制面并回放预读字节"
    S->>S: "执行 TLS 握手"
    alt "TLS 握手失败"
        S-->>C: "直接关闭连接"
    else "TLS 握手成功"
        C->>S: "发送 HTTP POST /l4t/connect · X-L4T-Type: login"
        alt "HTTP 非法或鉴权失败"
            S-->>C: "响应 HTTP 404 Not Found 并关闭连接"
        else "鉴权通过"
            S-->>C: "响应 HTTP 200 OK 含 X-L4T-Run-Id 并升级连接"
            S-->>C: "下发 pool_count 个 ReqWorkConn"
            loop "每个 ReqWorkConn"
                C->>M: "新建 TLS 连接，同样携带 server_sni"
                M->>S: "路由至控制面完成 TLS 与 HTTP 握手 · X-L4T-Type: work"
                S->>S: "校验通过后放入该会话的工作连接池"
            end
        end
    end
```

- **代理注册与数据透传**：控制会话就绪后，客户端按配置发送代理注册请求；外部流量命中对应路由后，服务端从该会话工作连接池取一条预建 TLS 连接，写入 `StartWorkConn` 指定目标代理名称，客户端随后拨号本地目标服务并完成全双工四层透传。
- **健康检查联动**：代理启用 `health_check` 后，客户端周期对本地服务执行四层 TCP 探测；探测成功触发注册上线，失败达到阈值则主动发送注销请求下线，恢复后自动重新注册。

### 3. 心跳保活、断线重连与资源回收

- **心跳保活**：客户端周期发送心跳，服务端响应并刷新活跃时间；任意一端长时间未收到对方心跳则主动断开当前控制会话。
- **服务端回收**：控制会话断开或被同 `runId` 的新连接接管时，排空并关闭该会话预建的工作连接，并从端口复用层注销该会话的全部代理路由；非固定端口无剩余活跃路由时自动释放监听。
- **客户端启动与重连**：CLI 模式首次登录失败后固定间隔重试；GUI 模式首次登录失败立即返回错误供界面提示。会话成功建立后，后台统一监听断开事件并以指数退避策略重连，复用原有 `runId` 恢复全部代理。

---

## 三、通信协议规范

### 1. HTTP Upgrade 接入握手

客户端通过 TLS 连接命中服务端控制面后，使用 HTTP/1.1 报文完成连接类型区分与鉴权：

- **请求行**：`POST /l4t/connect HTTP/1.1`
- **关键请求头**：

| Header | 用途 |
| :--- | :--- |
| `X-L4T-Type` | 连接类型：`login`（控制连接）或 `work`（工作连接） |
| `X-L4T-Timestamp` | Unix 秒级时间戳 |
| `X-L4T-Auth` | 基于 `token + timestamp` 计算的 MD5 认证摘要 |
| `X-L4T-Run-Id` | 客户端会话标识；首次登录留空由服务端分配，重连及工作连接需携带 |
| `X-L4T-Pool-Count` | 仅 `login` 携带，声明期望预建的工作连接池数量 |
| `X-L4T-Version` | 仅 `login` 携带，客户端版本号 |

- **响应语义**：
  - 校验通过：返回 `HTTP/1.1 200 OK`、`Connection: Upgrade`、`X-L4T-Run-Id`、`X-L4T-Version`，随后升级为控制面二进制帧协议（`login`）或等待 `StartWorkConn` 后转入纯字节流透传（`work`）；
  - 鉴权失败、未知类型、非法 HTTP 请求，或 `work` 连接对应的会话不存在、已关闭或连接池已满：返回 `HTTP/1.1 404 Not Found` 并关闭连接。

### 2. 控制面二进制帧格式

升级后传输的所有控制信令均采用固定 5 字节帧头加 JSON 载荷的二进制帧格式：

```text
+------------+----------------------+--------------------------+
|  1 Byte    |       4 Bytes        |        N Bytes           |
| Type Byte  | Payload Length (BE)  |  JSON UTF-8 Payload      |
+------------+----------------------+--------------------------+
```

| Type 字节 | 常量名 | 方向 | 说明 |
| :---: | :--- | :--- | :--- |
| `'p'` | `TypeNewProxy` | Client → Server | 携带 `ProxyName`、`RemotePort` 与可选 `RemoteSNIs`，请求注册端口或 SNI 路由 |
| `'2'` | `TypeNewProxyResp` | Server → Client | 返回代理注册结果及错误信息 |
| `'c'` | `TypeCloseProxy` | Client → Server | 注销指定代理路由；若非固定端口已无活跃路由则释放监听 |
| `'r'` | `TypeReqWorkConn` | Server → Client | 请求客户端补充预建工作连接 |
| `'s'` | `TypeStartWorkConn` | Server → Client | 在工作连接上指明关联的 `ProxyName`，随后进入全双工透传 |
| `'h'` | `TypePing` | Client → Server | 客户端心跳探测 |
| `'4'` | `TypePong` | Server → Client | 服务端心跳响应 |
