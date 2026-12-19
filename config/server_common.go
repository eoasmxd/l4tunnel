// Copyright 2016 fatedier, fatedier@gmail.com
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

package config

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const forwardSectionPrefix = "forward."

// StaticForwardConf 服务端静态外部转发规则配置。
// StaticForwardConf holds a server-side static external forwarding rule.
type StaticForwardConf struct {
	Name       string
	BindAddr   string
	BindPort   int
	BindSNIs   []string
	TargetAddr string
	TargetPort int
}

// ServerCommonConf 服务端全局配置。
// ServerCommonConf holds global server configuration.
type ServerCommonConf struct {
	BindAddr       string
	BindPort       int
	BindSNIs       []string
	ProxyBindAddr  string
	LogLevel       string
	Token          string
	TLSCertFile    string
	TLSKeyFile     string
	StaticForwards []StaticForwardConf
}

func GetDefaultServerConf() ServerCommonConf {
	return ServerCommonConf{
		BindAddr:      "0.0.0.0",
		BindPort:      3007,
		ProxyBindAddr: "0.0.0.0",
		LogLevel:      "info",
		Token:         "",
	}
}

func UnmarshalServerConfFromIni(content string) (cfg ServerCommonConf, err error) {
	cfg = GetDefaultServerConf()

	conf, err := ParseIni(content)
	if err != nil {
		return ServerCommonConf{}, fmt.Errorf("parse ini conf file error: %v", err)
	}

	var (
		tmpStr string
		ok     bool
	)
	if tmpStr, ok = conf.Get("common", "bind_addr"); ok {
		cfg.BindAddr = tmpStr
	}

	if tmpStr, ok = conf.Get("common", "bind_port"); ok {
		v, err := strconv.Atoi(tmpStr)
		if err != nil || v <= 0 || v > 65535 {
			return ServerCommonConf{}, fmt.Errorf("parse conf error: invalid bind_port")
		}
		cfg.BindPort = v
	}

	if tmpStr, ok = conf.Get("common", "bind_sni"); ok {
		bindSNIs, parseErr := ParseSNIList(tmpStr)
		if parseErr != nil {
			return ServerCommonConf{}, fmt.Errorf("parse conf error: invalid bind_sni: %v", parseErr)
		}
		cfg.BindSNIs = bindSNIs
	}

	if tmpStr, ok = conf.Get("common", "proxy_bind_addr"); ok {
		cfg.ProxyBindAddr = tmpStr
	} else {
		cfg.ProxyBindAddr = cfg.BindAddr
	}

	if tmpStr, ok = conf.Get("common", "log_level"); ok {
		cfg.LogLevel = tmpStr
	}

	cfg.Token, _ = conf.Get("common", "token")
	cfg.TLSCertFile, _ = conf.Get("common", "tls_cert_file")
	cfg.TLSKeyFile, _ = conf.Get("common", "tls_key_file")

	sectionNames := make([]string, 0, len(conf))
	for sectionName := range conf {
		if sectionName == "common" {
			continue
		}
		sectionNames = append(sectionNames, sectionName)
	}
	sort.Strings(sectionNames)

	for _, sectionName := range sectionNames {
		if !strings.HasPrefix(sectionName, forwardSectionPrefix) {
			return ServerCommonConf{}, fmt.Errorf("parse conf error: unknown section [%s]", sectionName)
		}
		forwardName := strings.TrimSpace(strings.TrimPrefix(sectionName, forwardSectionPrefix))
		if forwardName == "" {
			return ServerCommonConf{}, fmt.Errorf("parse conf error: empty forward name in section [%s]", sectionName)
		}
		forwardCfg, parseErr := parseStaticForwardConf(forwardName, conf[sectionName], cfg.BindAddr, cfg.BindPort)
		if parseErr != nil {
			return ServerCommonConf{}, parseErr
		}
		cfg.StaticForwards = append(cfg.StaticForwards, forwardCfg)
	}

	return cfg, nil
}

func parseStaticForwardConf(forwardName string, section map[string]string, defaultBindAddr string, defaultBindPort int) (StaticForwardConf, error) {
	forwardCfg := StaticForwardConf{
		Name:       forwardName,
		BindAddr:   defaultBindAddr,
		BindPort:   defaultBindPort,
		TargetAddr: "127.0.0.1",
	}

	if rawBindAddr, exists := section["bind_addr"]; exists && strings.TrimSpace(rawBindAddr) != "" {
		forwardCfg.BindAddr = strings.TrimSpace(rawBindAddr)
	}

	if rawBindPort, exists := section["bind_port"]; exists && strings.TrimSpace(rawBindPort) != "" {
		bindPort, err := strconv.Atoi(strings.TrimSpace(rawBindPort))
		if err != nil || bindPort <= 0 || bindPort > 65535 {
			return StaticForwardConf{}, fmt.Errorf("parse conf error: forward [%s] invalid bind_port", forwardName)
		}
		forwardCfg.BindPort = bindPort
	}

	if rawBindSNI, exists := section["bind_sni"]; exists {
		bindSNIs, err := ParseSNIList(rawBindSNI)
		if err != nil {
			return StaticForwardConf{}, fmt.Errorf("parse conf error: forward [%s] invalid bind_sni: %v", forwardName, err)
		}
		forwardCfg.BindSNIs = bindSNIs
	}

	if rawTargetAddr, exists := section["target_addr"]; exists && strings.TrimSpace(rawTargetAddr) != "" {
		forwardCfg.TargetAddr = strings.TrimSpace(rawTargetAddr)
	}

	if rawTargetPort, exists := section["target_port"]; exists && strings.TrimSpace(rawTargetPort) != "" {
		targetPort, err := strconv.Atoi(strings.TrimSpace(rawTargetPort))
		if err != nil || targetPort <= 0 || targetPort > 65535 {
			return StaticForwardConf{}, fmt.Errorf("parse conf error: forward [%s] invalid target_port", forwardName)
		}
		forwardCfg.TargetPort = targetPort
	} else {
		return StaticForwardConf{}, fmt.Errorf("parse conf error: forward [%s] target_port not found", forwardName)
	}

	return forwardCfg, nil
}

func (cfg *ServerCommonConf) Check() (err error) {
	if (cfg.TLSCertFile != "" && cfg.TLSKeyFile == "") || (cfg.TLSCertFile == "" && cfg.TLSKeyFile != "") {
		return fmt.Errorf("Parse conf error: tls_cert_file and tls_key_file must be set together")
	}
	normalizedBindSNIs, err := NormalizeSNIs(cfg.BindSNIs)
	if err != nil {
		return fmt.Errorf("Parse conf error: invalid bind_sni: %v", err)
	}
	cfg.BindSNIs = normalizedBindSNIs

	for index := range cfg.StaticForwards {
		forwardCfg := &cfg.StaticForwards[index]
		if forwardCfg.BindPort <= 0 || forwardCfg.BindPort > 65535 {
			return fmt.Errorf("Parse conf error: forward [%s] invalid bind_port", forwardCfg.Name)
		}
		if strings.TrimSpace(forwardCfg.TargetAddr) == "" {
			return fmt.Errorf("Parse conf error: forward [%s] empty target_addr", forwardCfg.Name)
		}
		if forwardCfg.TargetPort <= 0 || forwardCfg.TargetPort > 65535 {
			return fmt.Errorf("Parse conf error: forward [%s] invalid target_port", forwardCfg.Name)
		}
		normalizedForwardSNIs, normErr := NormalizeSNIs(forwardCfg.BindSNIs)
		if normErr != nil {
			return fmt.Errorf("Parse conf error: forward [%s] invalid bind_sni: %v", forwardCfg.Name, normErr)
		}
		forwardCfg.BindSNIs = normalizedForwardSNIs
	}
	return nil
}
