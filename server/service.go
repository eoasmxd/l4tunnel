// Copyright 2017 fatedier, fatedier@gmail.com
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
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/eoasmxd/l4tunnel/config"
	"github.com/eoasmxd/l4tunnel/utils"
)

const connReadTimeout = 10 * time.Second

type Service struct {
	muxManager *PortMuxManager
	bindMux    *PortMux
	ctlManager *ControlManager
	pxyManager *ProxyManager
	tlsConfig  *tls.Config
	cfg        config.ServerCommonConf
}

func NewService(cfg config.ServerCommonConf) (*Service, error) {
	tlsConfig, err := utils.NewServerTLSConfig(cfg.TLSCertFile, cfg.TLSKeyFile)
	if err != nil {
		return nil, fmt.Errorf("create server tls config error: %v", err)
	}

	muxManager := NewPortMuxManager()
	svr := &Service{
		muxManager: muxManager,
		ctlManager: NewControlManager(),
		pxyManager: NewProxyManager(),
		tlsConfig:  tlsConfig,
		cfg:        cfg,
	}

	bindMux, err := muxManager.Register(
		cfg.BindAddr,
		cfg.BindPort,
		"l4ts:control",
		cfg.BindSNIs,
		true,
		svr.handleControlConn,
	)
	if err != nil {
		muxManager.CloseAll()
		return nil, fmt.Errorf("create server listener error: %v", err)
	}
	svr.bindMux = bindMux

	for _, forwardCfg := range cfg.StaticForwards {
		_, regErr := muxManager.Register(
			forwardCfg.BindAddr,
			forwardCfg.BindPort,
			"forward:"+forwardCfg.Name,
			forwardCfg.BindSNIs,
			true,
			svr.newStaticForwardHandler(forwardCfg),
		)
		if regErr != nil {
			muxManager.CloseAll()
			return nil, fmt.Errorf("register static forward [%s] error: %v", forwardCfg.Name, regErr)
		}
		targetAddr := net.JoinHostPort(forwardCfg.TargetAddr, strconv.Itoa(forwardCfg.TargetPort))
		if len(forwardCfg.BindSNIs) > 0 {
			utils.Info("static forward [%s] listen on %s:%d sni %v -> %s",
				forwardCfg.Name, forwardCfg.BindAddr, forwardCfg.BindPort, forwardCfg.BindSNIs, targetAddr)
		} else {
			utils.Info("static forward [%s] listen on %s:%d (default) -> %s",
				forwardCfg.Name, forwardCfg.BindAddr, forwardCfg.BindPort, targetAddr)
		}
	}

	if len(cfg.BindSNIs) > 0 {
		utils.Info("l4ts tcp listen on %s:%d sni %v", cfg.BindAddr, cfg.BindPort, cfg.BindSNIs)
	} else {
		utils.Info("l4ts tcp listen on %s:%d", cfg.BindAddr, cfg.BindPort)
	}
	return svr, nil
}

func (svr *Service) Run() {
	svr.bindMux.WaitClosed()
}

func (svr *Service) newStaticForwardHandler(forwardCfg config.StaticForwardConf) ConnHandler {
	targetAddr := net.JoinHostPort(forwardCfg.TargetAddr, strconv.Itoa(forwardCfg.TargetPort))
	return func(rawConn net.Conn, peekedBytes []byte) {
		targetConn, err := utils.ConnectServer(targetAddr)
		if err != nil {
			utils.Warn("static forward [%s] connect target [%s] error: %v", forwardCfg.Name, targetAddr, err)
			_ = rawConn.Close()
			return
		}
		utils.JoinWithPrefix(targetConn, rawConn, peekedBytes)
	}
}

func (svr *Service) handleControlConn(rawConn net.Conn, peekedBytes []byte) {
	prefixedConn := utils.NewPrefixedConn(rawConn, peekedBytes)
	tlsConn := tls.Server(prefixedConn, svr.tlsConfig)
	_ = tlsConn.SetDeadline(time.Now().Add(connReadTimeout))
	if err := tlsConn.Handshake(); err != nil {
		_ = tlsConn.Close()
		return
	}
	_ = tlsConn.SetWriteDeadline(time.Time{})

	req, err := http.ReadRequest(bufio.NewReader(tlsConn))
	if err != nil {
		utils.WriteHttp404(tlsConn)
		_ = tlsConn.Close()
		return
	}

	timestampStr := req.Header.Get("X-L4T-Timestamp")
	ts, _ := strconv.ParseInt(timestampStr, 10, 64)
	authKey := req.Header.Get("X-L4T-Auth")
	if authKey == "" || utils.GetAuthKey(svr.cfg.Token, ts) != authKey {
		utils.WriteHttp404(tlsConn)
		_ = tlsConn.Close()
		return
	}

	connType := req.Header.Get("X-L4T-Type")
	runId := req.Header.Get("X-L4T-Run-Id")

	if connType == "login" {
		if runId == "" {
			var idErr error
			runId, idErr = utils.RandId()
			if idErr != nil {
				_ = tlsConn.Close()
				return
			}
		}
		upgradeResp := fmt.Sprintf("HTTP/1.1 200 OK\r\nConnection: Upgrade\r\nX-L4T-Run-Id: %s\r\nX-L4T-Version: %s\r\n\r\n", runId, utils.Version())
		if _, err := io.WriteString(tlsConn, upgradeResp); err != nil {
			_ = tlsConn.Close()
			return
		}
		_ = tlsConn.SetDeadline(time.Time{})

		poolCount, _ := strconv.Atoi(req.Header.Get("X-L4T-Pool-Count"))
		version := req.Header.Get("X-L4T-Version")
		if err := svr.RegisterControl(tlsConn, runId, version, poolCount); err != nil {
			_ = tlsConn.Close()
		}
	} else if connType == "work" {
		svr.RegisterWorkConn(tlsConn, runId)
	} else {
		utils.WriteHttp404(tlsConn)
		_ = tlsConn.Close()
	}
}

func (svr *Service) RegisterControl(ctlConn net.Conn, runId string, version string, poolCount int) error {
	xl := utils.NewLogger().AppendPrefix(runId)
	ctx := utils.NewLogContext(context.Background(), xl)
	xl.Info("client login info: ip [%s] version [%s]", ctlConn.RemoteAddr().String(), version)

	ctl := NewControl(ctx, svr.pxyManager, svr.muxManager, ctlConn, runId, poolCount, svr.cfg)

	if oldCtl := svr.ctlManager.Add(runId, ctl); oldCtl != nil {
		oldCtl.WaitClosed()
	}

	ctl.Start()

	go func() {
		ctl.WaitClosed()
		svr.ctlManager.Del(runId, ctl)
	}()
	return nil
}

func (svr *Service) RegisterWorkConn(workConn net.Conn, runId string) {
	xl := utils.NewLogger()
	ctl, exist := svr.ctlManager.GetById(runId)
	if !exist {
		xl.Warn("No client control found for run id [%s]", runId)
		utils.WriteHttp404(workConn)
		workConn.Close()
		return
	}
	if !ctl.CanAcceptWorkConn() {
		ctl.xl.Debug("workConnCh is full or control is closed, reject work connection")
		utils.WriteHttp404(workConn)
		workConn.Close()
		return
	}

	upgradeResp := fmt.Sprintf("HTTP/1.1 200 OK\r\nConnection: Upgrade\r\nX-L4T-Run-Id: %s\r\nX-L4T-Version: %s\r\n\r\n", runId, utils.Version())
	if _, err := io.WriteString(workConn, upgradeResp); err != nil {
		workConn.Close()
		return
	}
	workConn.SetReadDeadline(time.Time{})

	ctl.RegisterWorkConn(workConn)
}
