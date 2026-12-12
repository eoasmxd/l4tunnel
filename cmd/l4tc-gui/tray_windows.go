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
	_ "embed"
	"encoding/binary"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

//go:embed icon.ico
var embeddedIconICO []byte

const (
	wmNull          = 0x0000
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmEndSession    = 0x0016
	wmCommand       = 0x0111
	wmUser          = 0x0400
	wmTrayIcon      = wmUser + 1
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfPopup     = 0x00000010
	mfSeparator = 0x00000800

	tpmLeftAlign   = 0x0000
	tpmBottomAlign = 0x0020
	tpmRightButton = 0x0002

	smCxSmIcon     = 49
	smCySmIcon     = 50
	idiApplication = 32512

	menuIDToggle = 1001
	menuIDQuit   = 1002
)

var (
	trayUser32DLL   = syscall.NewLazyDLL("user32.dll")
	trayShell32DLL  = syscall.NewLazyDLL("shell32.dll")
	trayKernel32DLL = syscall.NewLazyDLL("kernel32.dll")

	procGetModuleHandleW       = trayKernel32DLL.NewProc("GetModuleHandleW")
	procRegisterClassExW       = trayUser32DLL.NewProc("RegisterClassExW")
	procCreateWindowExW        = trayUser32DLL.NewProc("CreateWindowExW")
	procDestroyWindow          = trayUser32DLL.NewProc("DestroyWindow")
	procDefWindowProcW         = trayUser32DLL.NewProc("DefWindowProcW")
	procGetMessageW            = trayUser32DLL.NewProc("GetMessageW")
	procTranslateMessage       = trayUser32DLL.NewProc("TranslateMessage")
	procDispatchMessageW       = trayUser32DLL.NewProc("DispatchMessageW")
	procPostQuitMessage        = trayUser32DLL.NewProc("PostQuitMessage")
	procPostMessageW           = trayUser32DLL.NewProc("PostMessageW")
	procSetForegroundWindow    = trayUser32DLL.NewProc("SetForegroundWindow")
	procCreatePopupMenu        = trayUser32DLL.NewProc("CreatePopupMenu")
	procAppendMenuW            = trayUser32DLL.NewProc("AppendMenuW")
	procTrackPopupMenu         = trayUser32DLL.NewProc("TrackPopupMenu")
	procDestroyMenu            = trayUser32DLL.NewProc("DestroyMenu")
	procGetCursorPos           = trayUser32DLL.NewProc("GetCursorPos")
	procGetSystemMetrics       = trayUser32DLL.NewProc("GetSystemMetrics")
	procCreateIconFromResource = trayUser32DLL.NewProc("CreateIconFromResourceEx")
	procLoadIconW              = trayUser32DLL.NewProc("LoadIconW")
	procDestroyIcon            = trayUser32DLL.NewProc("DestroyIcon")
	procRegisterWindowMessageW = trayUser32DLL.NewProc("RegisterWindowMessageW")
	procShellNotifyIconW       = trayShell32DLL.NewProc("Shell_NotifyIconW")
	procMessageBoxW            = trayUser32DLL.NewProc("MessageBoxW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  uintptr
	lpszClassName uintptr
	hIconSm       uintptr
}

type winPoint struct {
	x int32
	y int32
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

// notifyIconDataW 对齐 Windows Shell v5 (V2) 的 NOTIFYICONDATAW 结构。
type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
}

type trayProxyItem struct {
	name       string
	localAddr  string
	remotePort int
}

type trayViewState struct {
	running      bool
	tip          string
	serverLine   string
	proxiesLabel string
	proxies      []trayProxyItem
}

var activeTray *trayApp

type trayApp struct {
	hwnd              uintptr
	hIcon             uintptr
	customIcon        bool
	taskbarCreatedMsg uint32
	view              trayViewState
	onToggle          func()
	onExit            func()
	cleanedUp         bool
}

func newTrayApp(initialView trayViewState, onToggle func(), onExit func()) (*trayApp, error) {
	tray := &trayApp{
		view:     initialView,
		onToggle: onToggle,
		onExit:   onExit,
	}
	activeTray = tray

	hInst, _, _ := procGetModuleHandleW.Call(0)
	tray.hIcon, tray.customIcon = loadEmbeddedIcon()

	className, err := syscall.UTF16PtrFromString("L4TunnelTrayWindow")
	if err != nil {
		return nil, err
	}
	wndProcCb := syscall.NewCallback(trayWndProc)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   wndProcCb,
		hInstance:     hInst,
		hIcon:         tray.hIcon,
		lpszClassName: uintptr(unsafe.Pointer(className)),
	}
	if ret, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); ret == 0 {
		return nil, callErr
	}

	windowTitle, _ := syscall.UTF16PtrFromString("L4Tunnel")
	hwnd, _, callErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	runtime.KeepAlive(className)
	runtime.KeepAlive(windowTitle)
	if hwnd == 0 {
		return nil, callErr
	}
	tray.hwnd = hwnd

	taskbarMsgName, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbarMsgName)))
	runtime.KeepAlive(taskbarMsgName)
	tray.taskbarCreatedMsg = uint32(msgID)

	if !tray.notifyIcon(nimAdd) {
		procDestroyWindow.Call(hwnd)
		if tray.customIcon && tray.hIcon != 0 {
			procDestroyIcon.Call(tray.hIcon)
			tray.hIcon = 0
		}
		activeTray = nil
		return nil, fmt.Errorf("Shell_NotifyIconW failed")
	}
	return tray, nil
}

func (tray *trayApp) run() {
	defer tray.cleanup()
	var message winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&message)))
	}
}

func (tray *trayApp) updateView(view trayViewState) {
	if tray.cleanedUp {
		return
	}
	tipChanged := tray.view.tip != view.tip
	tray.view = view
	if tipChanged {
		tray.notifyIcon(nimModify)
	}
}

func (tray *trayApp) notifyIcon(action uint32) bool {
	nid := notifyIconDataW{
		cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:             tray.hwnd,
		uID:              1,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTrayIcon,
		hIcon:            tray.hIcon,
	}
	setUTF16Fixed(&nid.szTip, tray.view.tip)
	ret, _, _ := procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
	runtime.KeepAlive(&nid)
	return ret != 0
}

func (tray *trayApp) showContextMenu() {
	view := tray.view

	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendMenuItem(hMenu, mfString|mfGrayed, 0, view.serverLine)

	hSubMenu, _, _ := procCreatePopupMenu.Call()
	if hSubMenu != 0 {
		if len(view.proxies) == 0 {
			appendMenuItem(hSubMenu, mfString|mfGrayed, 0, ui.menuProxiesEmpty)
		} else {
			for _, proxyItem := range view.proxies {
				label := fmt.Sprintf("%s: %s -> :%d", proxyItem.name, proxyItem.localAddr, proxyItem.remotePort)
				appendMenuItem(hSubMenu, mfString|mfGrayed, 0, label)
			}
		}
		appendMenuItem(hMenu, mfString|mfPopup, hSubMenu, view.proxiesLabel)
	}

	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	toggleLabel := ui.menuStart
	if view.running {
		toggleLabel = ui.menuStop
	}
	appendMenuItem(hMenu, mfString, menuIDToggle, toggleLabel)
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendMenuItem(hMenu, mfString, menuIDQuit, ui.menuQuit)

	var cursorPos winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursorPos)))
	procSetForegroundWindow.Call(tray.hwnd)
	procTrackPopupMenu.Call(
		hMenu,
		tpmLeftAlign|tpmBottomAlign|tpmRightButton,
		uintptr(cursorPos.x),
		uintptr(cursorPos.y),
		0,
		tray.hwnd,
		0,
	)
	procPostMessageW.Call(tray.hwnd, wmNull, 0, 0)
}

func (tray *trayApp) cleanup() {
	if tray.cleanedUp {
		return
	}
	tray.cleanedUp = true

	if tray.onExit != nil {
		tray.onExit()
	}

	nid := notifyIconDataW{
		cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:   tray.hwnd,
		uID:    1,
	}
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	runtime.KeepAlive(&nid)

	if tray.customIcon && tray.hIcon != 0 {
		procDestroyIcon.Call(tray.hIcon)
		tray.hIcon = 0
	}
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	tray := activeTray
	if tray != nil {
		if tray.taskbarCreatedMsg != 0 && msg == tray.taskbarCreatedMsg {
			if !tray.cleanedUp {
				tray.notifyIcon(nimAdd)
			}
			return 0
		}

		switch msg {
		case wmTrayIcon:
			event := uint32(lParam)
			if event == wmRButtonUp {
				tray.showContextMenu()
				return 0
			}
			if event == wmLButtonDblClk && tray.onToggle != nil {
				tray.onToggle()
				return 0
			}
		case wmCommand:
			cmdID := uint32(wParam) & 0xFFFF
			switch cmdID {
			case menuIDToggle:
				if tray.onToggle != nil {
					tray.onToggle()
				}
			case menuIDQuit:
				tray.cleanup()
				procDestroyWindow.Call(hwnd)
			}
			return 0
		case wmClose:
			tray.cleanup()
			procDestroyWindow.Call(hwnd)
			return 0
		case wmEndSession:
			if wParam != 0 {
				tray.cleanup()
			}
			return 0
		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func loadEmbeddedIcon() (uintptr, bool) {
	cx, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	cy, _, _ := procGetSystemMetrics.Call(smCySmIcon)
	if cx == 0 {
		cx = 16
	}
	if cy == 0 {
		cy = 16
	}

	if len(embeddedIconICO) >= 6 &&
		binary.LittleEndian.Uint16(embeddedIconICO[0:2]) == 0 &&
		binary.LittleEndian.Uint16(embeddedIconICO[2:4]) == 1 {
		count := int(binary.LittleEndian.Uint16(embeddedIconICO[4:6]))
		bestIdx := -1
		bestSize := 0
		bestBits := 0
		targetSize := int(cx)

		for idx := 0; idx < count; idx++ {
			offset := 6 + idx*16
			if offset+16 > len(embeddedIconICO) {
				break
			}
			width := int(embeddedIconICO[offset])
			if width == 0 {
				width = 256
			}
			bits := int(binary.LittleEndian.Uint16(embeddedIconICO[offset+6 : offset+8]))
			bytesInRes := int(binary.LittleEndian.Uint32(embeddedIconICO[offset+8 : offset+12]))
			imgOff := int(binary.LittleEndian.Uint32(embeddedIconICO[offset+12 : offset+16]))
			if bytesInRes <= 0 || imgOff < 0 || imgOff+bytesInRes > len(embeddedIconICO) {
				continue
			}

			if bestIdx < 0 {
				bestIdx, bestSize, bestBits = idx, width, bits
				continue
			}

			curMatch := width >= targetSize
			bestMatch := bestSize >= targetSize
			if (curMatch && !bestMatch) ||
				(curMatch && bestMatch && (width < bestSize || (width == bestSize && bits > bestBits))) ||
				(!curMatch && !bestMatch && (width > bestSize || (width == bestSize && bits > bestBits))) {
				bestIdx, bestSize, bestBits = idx, width, bits
			}
		}

		if bestIdx >= 0 {
			offset := 6 + bestIdx*16
			bytesInRes := int(binary.LittleEndian.Uint32(embeddedIconICO[offset+8 : offset+12]))
			imgOff := int(binary.LittleEndian.Uint32(embeddedIconICO[offset+12 : offset+16]))
			imgData := embeddedIconICO[imgOff : imgOff+bytesInRes]
			hIcon, _, _ := procCreateIconFromResource.Call(
				uintptr(unsafe.Pointer(&imgData[0])),
				uintptr(len(imgData)),
				1,
				0x00030000,
				cx,
				cy,
				0,
			)
			runtime.KeepAlive(imgData)
			if hIcon != 0 {
				return hIcon, true
			}
		}
	}

	hDefault, _, _ := procLoadIconW.Call(0, idiApplication)
	return hDefault, false
}

func appendMenuItem(hMenu uintptr, flags uint32, id uintptr, label string) {
	ptr, err := syscall.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(ptr)))
	runtime.KeepAlive(ptr)
}

func setUTF16Fixed(dst *[128]uint16, text string) {
	setUTF16Buf(dst[:], text)
}

func setUTF16Buf(dst []uint16, text string) {
	if len(dst) == 0 {
		return
	}
	text = strings.ReplaceAll(text, "\x00", "")
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return
	}
	length := len(u16)
	if length > len(dst) {
		length = len(dst)
	}
	copy(dst, u16[:length])
	dst[len(dst)-1] = 0
}

func showErrorBox(title, message string) {
	title = strings.ReplaceAll(title, "\x00", "")
	message = strings.ReplaceAll(message, "\x00", "")
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	msgPtr, _ := syscall.UTF16PtrFromString(message)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(msgPtr)), uintptr(unsafe.Pointer(titlePtr)), 0x00000010)
	runtime.KeepAlive(titlePtr)
	runtime.KeepAlive(msgPtr)
}
