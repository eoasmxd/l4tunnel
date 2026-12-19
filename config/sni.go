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
	"net"
	"strings"
)

const maxDomainLabelLength = 63

// ParseSNIList 将逗号分隔的 SNI 配置字符串解析并归一化为去重后的列表。
// ParseSNIList parses and normalizes a comma-separated SNI configuration string into a deduplicated slice.
func ParseSNIList(rawList string) ([]string, error) {
	if strings.TrimSpace(rawList) == "" {
		return nil, nil
	}
	return NormalizeSNIs(strings.Split(rawList, ","))
}

// NormalizeSNIs 对 SNI 列表逐项执行归一化、格式校验并按首次出现顺序去重。
// NormalizeSNIs normalizes, validates, and deduplicates an SNI slice while preserving first-seen order.
func NormalizeSNIs(rawSNIs []string) ([]string, error) {
	if len(rawSNIs) == 0 {
		return nil, nil
	}

	seenSNIs := make(map[string]struct{}, len(rawSNIs))
	normalizedList := make([]string, 0, len(rawSNIs))
	for _, rawItem := range rawSNIs {
		normalizedItem, err := NormalizeSNI(rawItem)
		if err != nil {
			return nil, err
		}
		if _, exists := seenSNIs[normalizedItem]; exists {
			continue
		}
		seenSNIs[normalizedItem] = struct{}{}
		normalizedList = append(normalizedList, normalizedItem)
	}
	return normalizedList, nil
}

// NormalizeSNI 归一化并校验单个精确域名或单级泛域名（*.example.com）。
// NormalizeSNI normalizes and validates a single exact hostname or single-level wildcard hostname (*.example.com).
func NormalizeSNI(rawSNI string) (string, error) {
	normalized := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rawSNI)), ".")
	if normalized == "" {
		return "", fmt.Errorf("invalid empty SNI entry")
	}

	domainToValidate := normalized
	if strings.HasPrefix(normalized, "*.") {
		domainToValidate = strings.TrimPrefix(normalized, "*.")
		if domainToValidate == "" {
			return "", fmt.Errorf("invalid wildcard SNI %q", rawSNI)
		}
	}

	if strings.Contains(domainToValidate, "*") {
		return "", fmt.Errorf("invalid wildcard position in SNI %q", rawSNI)
	}

	labels := strings.Split(domainToValidate, ".")
	for _, label := range labels {
		if !isValidDomainLabel(label) {
			return "", fmt.Errorf("invalid SNI hostname %q", rawSNI)
		}
	}
	return normalized, nil
}

// NormalizeExactSNI 归一化并校验单个具体主机名，禁止通配符与字面 IP。
// NormalizeExactSNI normalizes and validates a single exact hostname, rejecting wildcards and literal IP addresses.
func NormalizeExactSNI(rawSNI string) (string, error) {
	normalized, err := NormalizeSNI(rawSNI)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(normalized, "*.") {
		return "", fmt.Errorf("wildcard SNI %q is not allowed", rawSNI)
	}
	if net.ParseIP(normalized) != nil {
		return "", fmt.Errorf("IP literal %q is not a valid SNI hostname", rawSNI)
	}
	return normalized, nil
}

func isValidDomainLabel(label string) bool {
	if label == "" || len(label) > maxDomainLabelLength {
		return false
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for index := 0; index < len(label); index++ {
		char := label[index]
		isLowerLetter := char >= 'a' && char <= 'z'
		isDigit := char >= '0' && char <= '9'
		isAllowedSymbol := char == '-' || char == '_'
		if !isLowerLetter && !isDigit && !isAllowedSymbol {
			return false
		}
	}
	return true
}

