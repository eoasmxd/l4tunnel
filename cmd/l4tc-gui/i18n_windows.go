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

import "syscall"

const primaryLangChinese = 0x04

type uiText struct {
	errTitle       string
	errGetExePath  string
	errChdir       string
	alreadyRunning string
	errLoadConfig  string
	errStartTunnel string
	errInitTray    string

	stateRunning string
	stateStopped string

	menuServerFormat  string
	menuProxiesFormat string
	menuProxiesEmpty  string
	menuStart         string
	menuStop          string
	menuQuit          string
	tipFormat         string
}

var zhUIText = uiText{
	errTitle:       "L4Tunnel 错误",
	errGetExePath:  "获取程序路径失败: %v",
	errChdir:       "切换工作目录失败: %v",
	alreadyRunning: "当前目录下已有一个 L4Tunnel 实例正在运行，请查看系统托盘。",
	errLoadConfig:  "读取配置文件 %s 失败: %v",
	errStartTunnel: "连接服务端 %s:%d 失败: %v",
	errInitTray:    "初始化系统托盘失败: %v",

	stateRunning: "运行中",
	stateStopped: "已停止",

	menuServerFormat:  "服务端: %s:%d (%s)",
	menuProxiesFormat: "映射配置 (%d)",
	menuProxiesEmpty:  "无映射配置",
	menuStart:         "启动",
	menuStop:          "停止",
	menuQuit:          "退出",
	tipFormat:         "L4Tunnel %s (%s)\n服务端: %s:%d",
}

var enUIText = uiText{
	errTitle:       "L4Tunnel Error",
	errGetExePath:  "Failed to get executable path: %v",
	errChdir:       "Failed to change working directory: %v",
	alreadyRunning: "An L4Tunnel instance is already running in this directory. Please check the system tray.",
	errLoadConfig:  "Failed to load config %s: %v",
	errStartTunnel: "Failed to connect to server %s:%d: %v",
	errInitTray:    "Failed to initialize system tray: %v",

	stateRunning: "Running",
	stateStopped: "Stopped",

	menuServerFormat:  "Server: %s:%d (%s)",
	menuProxiesFormat: "Proxies (%d)",
	menuProxiesEmpty:  "No proxies configured",
	menuStart:         "Start",
	menuStop:          "Stop",
	menuQuit:          "Quit",
	tipFormat:         "L4Tunnel %s (%s)\nServer: %s:%d",
}

var ui = detectUIText()

func detectUIText() uiText {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel32.NewProc("GetUserDefaultUILanguage")
	langID, _, _ := proc.Call()
	if uint16(langID)&0x3FF == primaryLangChinese {
		return zhUIText
	}
	return enUIText
}
