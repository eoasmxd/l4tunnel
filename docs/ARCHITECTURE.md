# L4Tunnel Architecture & Protocol

English | [简体中文](ARCHITECTURE.zh.md) · [Back to Project Home](../README.md)

This document describes L4Tunnel's layering, core mechanisms, and communication protocol. Built purely with the Go standard library and zero third-party dependencies, L4Tunnel provides Layer-4 TCP reverse tunneling, TLS encryption and authentication, and unified server-side port SNI multiplexing.

---

## 1. Layering & Module Layout

```mermaid
flowchart TD
    subgraph Entry["Entry · cmd"]
        l4tc["cmd/l4tc: Client CLI"]
        l4tc_gui["cmd/l4tc-gui: Windows tray client"]
        l4ts["cmd/l4ts: Server CLI"]
    end

    subgraph Client["Client Core · client"]
        c_svc["Session management & reconnection"]
        c_ctl["Control signaling, heartbeat & work connections"]
        c_pxy["Proxy state machine, health checks & forwarding"]
    end

    subgraph Server["Server Core · server"]
        s_svc["Service entry, auth & static forwards"]
        s_mux["Unified port SNI multiplexing"]
        s_ctl["Session management & work connection pool"]
        s_pxy["Proxy routing & traffic forwarding"]
    end

    subgraph Shared["Foundation · config / msg / utils"]
        cfg["config: INI parsing, config & SNI validation"]
        msg["msg: Protocol signals & binary frame codec"]
        util["utils: TLS, SNI peek, bidirectional relay, auth & logging"]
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

The project uses a flat single-level package layout, with strictly acyclic dependencies across the 6 top-level modules above:

### Package Dependencies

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

## 2. Core Mechanisms

### 1. Unified Port SNI Multiplexing & Routing

The server manages a unified port multiplexer keyed by `addr:port`. Every listening port, including the control port `bind_port`, follows the same rules:

- **Slot model**: Each port holds multiple **named SNI slots** supporting exact hostnames and single-level wildcards `*.example.com`, plus at most one **non-SNI fallback slot**, all first-come, first-served. Multi-hostname registration is pre-checked as a whole and applied atomically.
- **Match priority**: `Exact SNI` > `Single-level Wildcard SNI` > `Non-SNI Fallback` > close connection.
- **Uniform traffic model**:
  - **Server control plane**: occupies its named slot when `bind_sni` is set, or the control port's fallback slot when left blank;
  - **Static external forwards**: registered at startup; route conflicts abort startup, and matches replay peeked bytes before bidirectional passthrough;
  - **Dynamic client proxies**: registered at runtime with `remote_port` and optional `remote_sni`, sharing the same port with the control plane or other clients.
- **Peeking & fast path**: Ports without named SNI routes skip peeking and go straight to the fallback slot. Otherwise, the server non-destructively peeks the initial bytes for a TLS ClientHello SNI and hands any non-TLS traffic, timeouts, or peek fallbacks intact to the fallback slot.
- **Lifecycle cleanup**: Non-fixed ports carrying only dynamic proxies automatically close their listener and release the port once all active routes are deregistered.

### 2. Session Setup, Connection Pool & Health Checks

```mermaid
sequenceDiagram
    participant C as "Client"
    participant M as "Port Multiplexer"
    participant S as "Server Control Plane"

    S->>M: "Load or generate TLS cert at startup; register control plane & static forwards"
    C->>M: "Dial TLS using server_sni or fallback server_addr"
    M->>S: "Route by SNI or fallback to control plane and replay peeked bytes"
    S->>S: "Perform TLS handshake"
    alt "TLS handshake failed"
        S-->>C: "Close connection directly"
    else "TLS handshake succeeded"
        C->>S: "Send HTTP POST /l4t/connect · X-L4T-Type: login"
        alt "Invalid HTTP or auth failed"
            S-->>C: "Respond HTTP 404 Not Found and close connection"
        else "Authenticated"
            S-->>C: "Respond HTTP 200 OK with X-L4T-Run-Id and upgrade connection"
            S-->>C: "Send pool_count ReqWorkConn messages"
            loop "Each ReqWorkConn"
                C->>M: "Open new TLS connection carrying the same server_sni"
                M->>S: "Route to control plane for TLS & HTTP handshake · X-L4T-Type: work"
                S->>S: "Enqueue into the session's work connection pool"
            end
        end
    end
```

- **Proxy registration & data relay**: Once the control session is ready, the client submits proxy registration requests. When external traffic matches a route, the server draws a pre-established TLS connection from that session's pool, writes `StartWorkConn` with the target proxy name, and the client dials the local service to start full-duplex Layer-4 passthrough.
- **Health checks**: When `health_check` is enabled on a proxy, the client periodically probes the local service over TCP. A successful probe triggers registration; consecutive failures exceeding the threshold send a close request to deregister the proxy, and recovery re-registers it automatically.

### 3. Heartbeat, Reconnection & Resource Cleanup

- **Heartbeat**: The client sends periodic heartbeats and the server replies while refreshing activity timestamps; either side closes the control session if heartbeats time out.
- **Server cleanup**: When a control session disconnects or is taken over by a new connection with the same `runId`, the server drains and closes its pooled work connections and removes all of its proxy routes from the multiplexer. Non-fixed ports with no remaining active routes release their listeners automatically.
- **Client startup & reconnection**: The CLI retries initial login failures at a fixed interval, whereas the GUI returns the error immediately for display. Once a session is established, a background loop watches for disconnects and reconnects with exponential backoff, reusing the existing `runId` to restore all proxies.

---

## 3. Communication Protocol

### 1. HTTP Upgrade Handshake

After a TLS connection hits the server control plane, an HTTP/1.1 exchange identifies the connection type and authenticates the client:

- **Request line**: `POST /l4t/connect HTTP/1.1`
- **Key request headers**:

| Header | Purpose |
| :--- | :--- |
| `X-L4T-Type` | Connection type: `login` for control or `work` for data |
| `X-L4T-Timestamp` | Unix timestamp in seconds |
| `X-L4T-Auth` | MD5 authentication digest derived from `token + timestamp` |
| `X-L4T-Run-Id` | Session ID; empty on initial login to be assigned by the server, required on reconnects and work connections |
| `X-L4T-Pool-Count` | `login` only; desired number of pre-established work connections |
| `X-L4T-Version` | `login` only; client version string |

- **Response semantics**:
  - Success: returns `HTTP/1.1 200 OK`, `Connection: Upgrade`, `X-L4T-Run-Id`, and `X-L4T-Version`, then upgrades to the control-plane binary frame protocol for `login` or waits for `StartWorkConn` before raw byte-stream passthrough for `work`;
  - Auth failure, unknown type, malformed HTTP request, or a `work` connection whose session is missing, closed, or has a full pool: returns `HTTP/1.1 404 Not Found` and closes the connection.

### 2. Control-Plane Binary Frame Format

After upgrading, all control messages use a fixed 5-byte header followed by a JSON payload:

```text
+------------+----------------------+--------------------------+
|  1 Byte    |       4 Bytes        |        N Bytes           |
| Type Byte  | Payload Length (BE)  |  JSON UTF-8 Payload      |
+------------+----------------------+--------------------------+
```

| Type Byte | Constant | Direction | Description |
| :---: | :--- | :--- | :--- |
| `'p'` | `TypeNewProxy` | Client → Server | Carries `ProxyName`, `RemotePort`, and optional `RemoteSNIs` to register a port or SNI route |
| `'2'` | `TypeNewProxyResp` | Server → Client | Returns the proxy registration result and any error message |
| `'c'` | `TypeCloseProxy` | Client → Server | Deregisters the specified proxy route; releases the listener if a non-fixed port has no remaining active routes |
| `'r'` | `TypeReqWorkConn` | Server → Client | Requests additional pre-established work connections from the client |
| `'s'` | `TypeStartWorkConn` | Server → Client | Specifies the target `ProxyName` on a work connection before full-duplex passthrough begins |
| `'h'` | `TypePing` | Client → Server | Client heartbeat ping |
| `'4'` | `TypePong` | Server → Client | Server heartbeat pong |

