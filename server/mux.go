// Copyright 2026 eoasmxd (Modified for L4Tunnel)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package server

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eoasmxd/l4tunnel/utils"
)

const (
	sniFirstByteTimeout = 500 * time.Millisecond
	sniHandshakeTimeout = 5 * time.Second
)

// ConnHandler 处理分流后的原始连接及可选的预读字节。
// ConnHandler handles a dispatched raw connection along with any peeked prefix bytes.
type ConnHandler func(rawConn net.Conn, peekedBytes []byte)

type sniRoute struct {
	owner   string
	handler ConnHandler
}

// PortMux 在单个监听地址上维护多个命名 SNI 路由与至多一个无 SNI 兜底路由。
// PortMux maintains multiple named SNI routes and at most one fallback route on a single listen address.
type PortMux struct {
	listenAddr     string
	pinned         bool
	listener       net.Listener
	closedCh       chan struct{}
	closeOnce      sync.Once
	mu             sync.RWMutex
	exactRoutes    map[string]*sniRoute
	wildcardRoutes map[string]*sniRoute
	defaultRoute   *sniRoute
}

func newPortMux(listenAddr string, listener net.Listener) *PortMux {
	return &PortMux{
		listenAddr:     listenAddr,
		listener:       listener,
		closedCh:       make(chan struct{}),
		exactRoutes:    make(map[string]*sniRoute),
		wildcardRoutes: make(map[string]*sniRoute),
	}
}

func (mux *PortMux) start(onClosed func(*PortMux)) {
	defer func() {
		mux.Close()
		if onClosed != nil {
			onClosed(mux)
		}
	}()
	for {
		incomingConn, err := mux.listener.Accept()
		if err != nil {
			utils.Warn("port mux listener [%s] closed", mux.listenAddr)
			return
		}
		go mux.dispatchConnection(incomingConn)
	}
}

func (mux *PortMux) isClosed() bool {
	select {
	case <-mux.closedCh:
		return true
	default:
		return false
	}
}

func (mux *PortMux) WaitClosed() {
	<-mux.closedCh
}

func (mux *PortMux) Close() {
	mux.closeOnce.Do(func() {
		_ = mux.listener.Close()
		close(mux.closedCh)
	})
}

func (mux *PortMux) register(owner string, snis []string, pinned bool, handler ConnHandler) error {
	mux.mu.Lock()
	defer mux.mu.Unlock()

	if len(snis) == 0 {
		if mux.defaultRoute != nil {
			return fmt.Errorf("default route on [%s] is already in use by [%s]", mux.listenAddr, mux.defaultRoute.owner)
		}
		mux.defaultRoute = &sniRoute{
			owner:   owner,
			handler: handler,
		}
		if pinned {
			mux.pinned = true
		}
		return nil
	}

	for _, sni := range snis {
		if strings.HasPrefix(sni, "*.") {
			wildcardKey := strings.TrimPrefix(sni, "*")
			if existingRoute, exists := mux.wildcardRoutes[wildcardKey]; exists {
				return fmt.Errorf("SNI [%s] on [%s] is already in use by [%s]", sni, mux.listenAddr, existingRoute.owner)
			}
			continue
		}
		if existingRoute, exists := mux.exactRoutes[sni]; exists {
			return fmt.Errorf("SNI [%s] on [%s] is already in use by [%s]", sni, mux.listenAddr, existingRoute.owner)
		}
	}

	route := &sniRoute{
		owner:   owner,
		handler: handler,
	}
	for _, sni := range snis {
		if strings.HasPrefix(sni, "*.") {
			wildcardKey := strings.TrimPrefix(sni, "*")
			mux.wildcardRoutes[wildcardKey] = route
			continue
		}
		mux.exactRoutes[sni] = route
	}
	if pinned {
		mux.pinned = true
	}
	return nil
}

func (mux *PortMux) unregister(owner string, snis []string) bool {
	mux.mu.Lock()
	defer mux.mu.Unlock()

	if len(snis) == 0 {
		if mux.defaultRoute != nil && mux.defaultRoute.owner == owner {
			mux.defaultRoute = nil
		}
	} else {
		for _, sni := range snis {
			if strings.HasPrefix(sni, "*.") {
				wildcardKey := strings.TrimPrefix(sni, "*")
				if existingRoute, exists := mux.wildcardRoutes[wildcardKey]; exists && existingRoute.owner == owner {
					delete(mux.wildcardRoutes, wildcardKey)
				}
				continue
			}
			if existingRoute, exists := mux.exactRoutes[sni]; exists && existingRoute.owner == owner {
				delete(mux.exactRoutes, sni)
			}
		}
	}

	return !mux.pinned && mux.defaultRoute == nil && len(mux.exactRoutes) == 0 && len(mux.wildcardRoutes) == 0
}

func (mux *PortMux) dispatchConnection(rawConn net.Conn) {
	mux.mu.RLock()
	hasNamedRoutes := len(mux.exactRoutes) > 0 || len(mux.wildcardRoutes) > 0
	if !hasNamedRoutes {
		fallbackRoute := mux.defaultRoute
		mux.mu.RUnlock()
		if fallbackRoute == nil {
			_ = rawConn.Close()
			return
		}
		fallbackRoute.handler(rawConn, nil)
		return
	}
	hasDefault := mux.defaultRoute != nil
	mux.mu.RUnlock()

	firstByteTimeout := sniHandshakeTimeout
	if hasDefault {
		firstByteTimeout = sniFirstByteTimeout
	}
	serverName, peekedBytes, err := utils.PeekClientHelloSNI(rawConn, firstByteTimeout, sniHandshakeTimeout)
	if err != nil {
		_ = rawConn.Close()
		return
	}

	mux.mu.RLock()
	selectedRoute := mux.matchRouteLocked(serverName)
	mux.mu.RUnlock()
	if selectedRoute == nil {
		_ = rawConn.Close()
		return
	}
	selectedRoute.handler(rawConn, peekedBytes)
}

func (mux *PortMux) matchRouteLocked(serverName string) *sniRoute {
	if serverName != "" {
		if exactRoute, exists := mux.exactRoutes[serverName]; exists {
			return exactRoute
		}
		dotIndex := strings.IndexByte(serverName, '.')
		if dotIndex > 0 {
			wildcardKey := serverName[dotIndex:]
			if wildcardRoute, exists := mux.wildcardRoutes[wildcardKey]; exists {
				return wildcardRoute
			}
		}
	}
	return mux.defaultRoute
}

// PortMuxManager 统一管理服务端所有监听地址的 PortMux 生命周期与动态回收。
// PortMuxManager manages the lifecycle and dynamic reclamation of PortMux instances across all server listen addresses.
type PortMuxManager struct {
	mu    sync.Mutex
	muxes map[string]*PortMux
}

func NewPortMuxManager() *PortMuxManager {
	return &PortMuxManager{
		muxes: make(map[string]*PortMux),
	}
}

func (manager *PortMuxManager) removeMux(listenAddr string, targetMux *PortMux) {
	manager.mu.Lock()
	defer manager.mu.Unlock()

	if currentMux, exists := manager.muxes[listenAddr]; exists && currentMux == targetMux {
		delete(manager.muxes, listenAddr)
	}
}

// Register 按监听地址与端口复用或新建 PortMux 并原子注册路由。
// Register reuses or creates a PortMux for the listen address and port and atomically registers the route.
func (manager *PortMuxManager) Register(bindAddr string, bindPort int, owner string, snis []string, pinned bool, handler ConnHandler) (*PortMux, error) {
	listenAddr := net.JoinHostPort(bindAddr, strconv.Itoa(bindPort))

	manager.mu.Lock()
	defer manager.mu.Unlock()

	if existingMux, exists := manager.muxes[listenAddr]; exists {
		if existingMux.isClosed() {
			delete(manager.muxes, listenAddr)
		} else {
			if err := existingMux.register(owner, snis, pinned, handler); err != nil {
				return nil, err
			}
			return existingMux, nil
		}
	}

	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, err
	}
	newMux := newPortMux(listenAddr, listener)
	if err := newMux.register(owner, snis, pinned, handler); err != nil {
		newMux.Close()
		return nil, err
	}
	manager.muxes[listenAddr] = newMux
	go newMux.start(func(closedMux *PortMux) {
		manager.removeMux(listenAddr, closedMux)
	})
	return newMux, nil
}

// Unregister 注销指定路由，并在非固定端口无任何活跃路由时自动关闭监听释放端口。
// Unregister removes the specified route and closes the listener when a non-pinned port has no active routes left.
func (manager *PortMuxManager) Unregister(bindAddr string, bindPort int, owner string, snis []string) {
	listenAddr := net.JoinHostPort(bindAddr, strconv.Itoa(bindPort))

	manager.mu.Lock()
	defer manager.mu.Unlock()

	mux, exists := manager.muxes[listenAddr]
	if !exists {
		return
	}
	if mux.unregister(owner, snis) {
		mux.Close()
		delete(manager.muxes, listenAddr)
	}
}

// CloseAll 关闭并清空管理器下的全部端口复用监听器。
// CloseAll closes and clears all port multiplexer listeners managed by this manager.
func (manager *PortMuxManager) CloseAll() {
	manager.mu.Lock()
	muxList := make([]*PortMux, 0, len(manager.muxes))
	for listenAddr, mux := range manager.muxes {
		muxList = append(muxList, mux)
		delete(manager.muxes, listenAddr)
	}
	manager.mu.Unlock()

	for _, mux := range muxList {
		mux.Close()
	}
}

