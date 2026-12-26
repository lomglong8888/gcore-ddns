package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// ifaceAddr 是平台层提供的网卡地址及其标志位（非 Linux 平台 Flags 恒为 0）。
type ifaceAddr struct {
	Name  string
	IP    net.IP
	Flags uint32
}

// Linux netlink IFA_F_* 标志位，用于识别已废弃 / 临时 / 未完成 DAD 的 IPv6 地址。
const (
	ifaFlagTemporary  = 0x01
	ifaFlagOptimistic = 0x04
	ifaFlagDadFailed  = 0x08
	ifaFlagDeprecated = 0x20
	ifaFlagTentative  = 0x40
)

type IfaceInfo struct {
	Name string   `json:"name"`
	IPv4 []string `json:"ipv4"`
	IPv6 []string `json:"ipv6"`
}

// usableAddrs 返回 up 状态、非回环网卡上的可用地址（已排除链路本地、组播、已废弃 IPv6 等）。
func usableAddrs() []ifaceAddr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	up := map[string]bool{}
	for _, ifc := range ifaces {
		up[ifc.Name] = ifc.Flags&net.FlagUp != 0 && ifc.Flags&net.FlagLoopback == 0
	}
	var out []ifaceAddr
	for _, a := range platformAddrs() {
		if !up[a.Name] {
			continue
		}
		ip := a.IP
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			continue
		}
		if ip.To4() == nil && (!ip.IsGlobalUnicast() || !usableIPv6(a)) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// usableIPv6 排除已废弃、未完成 DAD、乐观地址等不可用 IPv6。
func usableIPv6(a ifaceAddr) bool {
	return a.Flags&(ifaFlagDeprecated|ifaFlagTentative|ifaFlagOptimistic|ifaFlagDadFailed) == 0
}

func isULA(ip net.IP) bool {
	if ip.To4() != nil || len(ip) != net.IPv6len {
		return false
	}
	return ip[0]&0xfe == 0xfc
}

// pickIPv6 在多个可用 IPv6 中挑选：优先非临时地址，其次全球单播，最后才用 ULA。
func pickIPv6(cands []ifaceAddr) net.IP {
	stable := make([]ifaceAddr, 0, len(cands))
	for _, a := range cands {
		if a.Flags&ifaFlagTemporary == 0 {
			stable = append(stable, a)
		}
	}
	if len(stable) > 0 {
		cands = stable
	}
	for _, a := range cands {
		if !isULA(a.IP) {
			return a.IP
		}
	}
	return cands[0].IP
}

// ListIfaces 列出可用网卡及其地址。
func ListIfaces() []IfaceInfo {
	out := []IfaceInfo{}
	idx := map[string]int{}
	for _, a := range usableAddrs() {
		i, ok := idx[a.Name]
		if !ok {
			i = len(out)
			idx[a.Name] = i
			out = append(out, IfaceInfo{Name: a.Name, IPv4: []string{}, IPv6: []string{}})
		}
		if v4 := a.IP.To4(); v4 != nil {
			out[i].IPv4 = append(out[i].IPv4, v4.String())
		} else {
			out[i].IPv6 = append(out[i].IPv6, a.IP.String())
		}
	}
	return out
}

// DetectIP 获取指定地址族（"4" 或 "6"）的地址。
func DetectIP(ctx context.Context, src IPSource, family string) (string, error) {
	if src.URL != "" {
		return detectFromURL(ctx, src.URL, family)
	}
	return detectFromIface(src.Iface, family)
}

func detectFromIface(name, family string) (string, error) {
	addrs := usableAddrs()
	wantV4 := family == "4"
	var cands []ifaceAddr
	if name != "" {
		for _, a := range addrs {
			if strings.EqualFold(a.Name, name) && (a.IP.To4() != nil) == wantV4 {
				cands = append(cands, a)
			}
		}
		if len(cands) == 0 {
			if ifaceExists(name) {
				return "", fmt.Errorf("网卡 %s 没有可用的 IPv%s 地址", name, family)
			}
			return "", fmt.Errorf("未找到网卡 %s", name)
		}
	} else {
		for _, a := range addrs {
			if (a.IP.To4() != nil) == wantV4 {
				cands = append(cands, a)
			}
		}
		if len(cands) == 0 {
			return "", fmt.Errorf("没有找到可用的 IPv%s 网卡地址", family)
		}
	}
	if wantV4 {
		return cands[0].IP.To4().String(), nil
	}
	return pickIPv6(cands).String(), nil
}

func ifaceExists(name string) bool {
	ifs, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, ifc := range ifs {
		if strings.EqualFold(ifc.Name, name) {
			return true
		}
	}
	return false
}

var (
	ipv4Re = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	ipv6Re = regexp.MustCompile(`[0-9a-fA-F:]{2,39}`)
)

func detectFromURL(ctx context.Context, rawURL, family string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "gcore-ddns/"+version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	ip := extractIP(string(body), family)
	if ip == "" {
		return "", fmt.Errorf("响应中未找到 IPv%s 地址", family)
	}
	return ip, nil
}

func matchFamily(ip net.IP, family string) bool {
	if ip == nil {
		return false
	}
	if family == "4" {
		return ip.To4() != nil
	}
	return ip.To4() == nil && ip.IsGlobalUnicast()
}

// extractIP 依次尝试：整体解析、JSON 字段遍历、正则提取。
func extractIP(body, family string) string {
	s := strings.TrimSpace(body)
	if ip := net.ParseIP(s); ip != nil && matchFamily(ip, family) {
		return ip.String()
	}
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		if ip := findIPInJSON(v, family); ip != "" {
			return ip
		}
	}
	if family == "4" {
		for _, cand := range ipv4Re.FindAllString(s, -1) {
			if ip := net.ParseIP(cand); ip != nil && ip.To4() != nil {
				return ip.To4().String()
			}
		}
		return ""
	}
	for _, cand := range ipv6Re.FindAllString(s, -1) {
		// 至少两个冒号，且为 "::" 压缩形式或完整 8 组，避免把时间串误判为 IPv6。
		colons := strings.Count(cand, ":")
		if colons < 2 || (!strings.Contains(cand, "::") && colons != 7) {
			continue
		}
		if ip := net.ParseIP(cand); ip != nil && matchFamily(ip, family) {
			return ip.String()
		}
	}
	return ""
}

func findIPInJSON(v any, family string) string {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if ip := net.ParseIP(s); ip != nil && matchFamily(ip, family) {
			return ip.String()
		}
	case map[string]any:
		for _, val := range t {
			if ip := findIPInJSON(val, family); ip != "" {
				return ip
			}
		}
	case []any:
		for _, val := range t {
			if ip := findIPInJSON(val, family); ip != "" {
				return ip
			}
		}
	}
	return ""
}
