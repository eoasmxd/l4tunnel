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

//go:build windows
// +build windows

package main

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"github.com/eoasmxd/l4tunnel/client"
	"github.com/eoasmxd/l4tunnel/config"
	"github.com/eoasmxd/l4tunnel/utils"
)

const (
	errorAlreadyExists = syscall.Errno(183)
	configFileName     = "l4tc.ini"
)

var (
	mainKernel32DLL = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutex = mainKernel32DLL.NewProc("CreateMutexW")
	procCloseHandle = mainKernel32DLL.NewProc("CloseHandle")
)

type tunnelController struct {
	cfg     config.ClientCommonConf
	pxyCfgs map[string]*config.TcpProxyConf
	service *client.Service
	tray    *trayApp
}

func newTunnelController(cfg config.ClientCommonConf, pxyCfgs map[string]*config.TcpProxyConf) *tunnelController {
	return &tunnelController{
		cfg:     cfg,
		pxyCfgs: pxyCfgs,
	}
}

func (ctrl *tunnelController) start() error {
	if ctrl.service != nil {
		return nil
	}
	svc := client.NewService(ctrl.cfg, ctrl.pxyCfgs)
	if err := svc.Start(); err != nil {
		svc.Close()
		return err
	}
	ctrl.service = svc
	if ctrl.tray != nil {
		ctrl.tray.updateView(ctrl.buildView(true))
	}
	return nil
}

func (ctrl *tunnelController) stop() {
	oldSvc := ctrl.service
	ctrl.service = nil
	if ctrl.tray != nil {
		ctrl.tray.updateView(ctrl.buildView(false))
	}
	if oldSvc != nil {
		go oldSvc.Close()
	}
}

func (ctrl *tunnelController) shutdown() {
	oldSvc := ctrl.service
	ctrl.service = nil
	if oldSvc != nil {
		oldSvc.Close()
	}
}

func (ctrl *tunnelController) toggle() {
	if ctrl.service != nil {
		ctrl.stop()
		return
	}
	if err := ctrl.start(); err != nil {
		showErrorBox(ui.errTitle, fmt.Sprintf(ui.errStartTunnel, ctrl.cfg.ServerAddr, ctrl.cfg.ServerPort, err))
	}
}

func (ctrl *tunnelController) buildView(running bool) trayViewState {
	items := make([]trayProxyItem, 0, len(ctrl.pxyCfgs))
	for _, proxyCfg := range ctrl.pxyCfgs {
		items = append(items, trayProxyItem{
			name:       proxyCfg.ProxyName,
			localAddr:  fmt.Sprintf("%s:%d", proxyCfg.LocalIp, proxyCfg.LocalPort),
			remotePort: proxyCfg.RemotePort,
		})
	}
	sort.Slice(items, func(left, right int) bool {
		return items[left].name < items[right].name
	})

	stateLabel := ui.stateStopped
	if running {
		stateLabel = ui.stateRunning
	}
	return trayViewState{
		running:      running,
		tip:          fmt.Sprintf(ui.tipFormat, utils.Version(), stateLabel, ctrl.cfg.ServerAddr, ctrl.cfg.ServerPort),
		serverLine:   fmt.Sprintf(ui.menuServerFormat, ctrl.cfg.ServerAddr, ctrl.cfg.ServerPort, stateLabel),
		proxiesLabel: fmt.Sprintf(ui.menuProxiesFormat, len(items)),
		proxies:      items,
	}
}

func main() {
	runtime.LockOSThread()

	exePath, err := os.Executable()
	if err != nil {
		showErrorBox(ui.errTitle, fmt.Sprintf(ui.errGetExePath, err))
		return
	}
	exeDir := filepath.Dir(exePath)
	if err := os.Chdir(exeDir); err != nil {
		showErrorBox(ui.errTitle, fmt.Sprintf(ui.errChdir, err))
		return
	}

	mutexHandle, alreadyRunning := acquireSingleInstanceMutex(exeDir)
	if alreadyRunning {
		showErrorBox("L4Tunnel", ui.alreadyRunning)
		return
	}
	if mutexHandle != 0 {
		defer procCloseHandle.Call(mutexHandle)
	}

	cfg, pxyCfgs, err := loadTunnelConfig(configFileName)
	if err != nil {
		showErrorBox(ui.errTitle, fmt.Sprintf(ui.errLoadConfig, configFileName, err))
		return
	}
	utils.InitLog(cfg.LogLevel)

	ctrl := newTunnelController(cfg, pxyCfgs)
	if err := ctrl.start(); err != nil {
		showErrorBox(ui.errTitle, fmt.Sprintf(ui.errStartTunnel, cfg.ServerAddr, cfg.ServerPort, err))
		return
	}

	createdTray, err := newTrayApp(ctrl.buildView(true), ctrl.toggle, ctrl.shutdown)
	if err != nil {
		ctrl.shutdown()
		showErrorBox(ui.errTitle, fmt.Sprintf(ui.errInitTray, err))
		return
	}
	ctrl.tray = createdTray

	createdTray.run()
}

func loadTunnelConfig(path string) (config.ClientCommonConf, map[string]*config.TcpProxyConf, error) {
	content, err := config.LoadConfFromFile(path)
	if err != nil {
		return config.ClientCommonConf{}, nil, err
	}
	cfg, err := config.UnmarshalClientConfFromIni(content)
	if err != nil {
		return config.ClientCommonConf{}, nil, err
	}
	pxyCfgs, err := config.LoadAllConfFromIni(content)
	if err != nil {
		return config.ClientCommonConf{}, nil, err
	}
	return cfg, pxyCfgs, nil
}

func acquireSingleInstanceMutex(dir string) (uintptr, bool) {
	sum := md5.Sum([]byte(strings.ToLower(filepath.Clean(dir))))
	name := "Local\\L4TunnelGUI_" + hex.EncodeToString(sum[:])
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}

	handle, _, callErr := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(namePtr)))
	runtime.KeepAlive(namePtr)
	if callErr == errorAlreadyExists {
		if handle != 0 {
			procCloseHandle.Call(handle)
		}
		return 0, true
	}
	return handle, false
}
