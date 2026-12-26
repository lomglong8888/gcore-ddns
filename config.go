package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultListen   = ":9876"
	defaultInterval = 300
	defaultTTL      = 300
	minInterval     = 10
	maxInterval     = 86400
	maxTTL          = 86400
)

// IPSource 描述某一地址族（IPv4 / IPv6）的获取方式：
// URL 非空时优先请求 URL 并从响应中提取地址，否则读取 Iface 指定网卡（留空自动选择）。
type IPSource struct {
	Enabled bool   `json:"enabled"`
	Iface   string `json:"iface"`
	URL     string `json:"url,omitempty"`
}

type Record struct {
	Zone    string `json:"zone"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
}

type Config struct {
	Listen   string   `json:"listen"`
	Token    string   `json:"token"`
	APIBase  string   `json:"api_base,omitempty"`
	Interval int      `json:"interval"`
	TTL      int      `json:"ttl"`
	IPv4     IPSource `json:"ipv4"`
	IPv6     IPSource `json:"ipv6"`
	Records  []Record `json:"records"`
}

// NormalizeListen 规范化监听地址：纯端口号自动补 ":"，空值回退默认。
func NormalizeListen(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return defaultListen
	}
	if isDigits(s) {
		return ":" + s
	}
	return s
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func DefaultConfig() Config {
	return Config{
		Listen:   defaultListen,
		Interval: defaultInterval,
		TTL:      defaultTTL,
		IPv4:     IPSource{Enabled: true},
		IPv6:     IPSource{Enabled: false},
		Records:  []Record{},
	}
}

// FQDN 返回记录的完整域名。Name 支持 "@"、子域名或完整域名。
func (r Record) FQDN() string {
	zone := strings.Trim(strings.ToLower(strings.TrimSpace(r.Zone)), ".")
	name := strings.Trim(strings.ToLower(strings.TrimSpace(r.Name)), ".")
	switch {
	case name == "" || name == "@":
		return zone
	case name == zone || strings.HasSuffix(name, "."+zone):
		return name
	default:
		return name + "." + zone
	}
}

func (r Record) Validate() error {
	if r.Zone == "" {
		return errors.New("主域名 (zone) 不能为空")
	}
	if err := validHostname(r.Zone); err != nil {
		return fmt.Errorf("主域名 %q 无效: %v", r.Zone, err)
	}
	if r.Type != "A" && r.Type != "AAAA" {
		return fmt.Errorf("记录类型只能是 A 或 AAAA，当前为 %q", r.Type)
	}
	fqdn := r.FQDN()
	if err := validHostname(fqdn); err != nil {
		return fmt.Errorf("记录 %q 无效: %v", fqdn, err)
	}
	return nil
}

func validHostname(h string) error {
	if h == "" || len(h) > 253 {
		return errors.New("长度不合法")
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 {
			return errors.New("标签长度不合法")
		}
		if label == "*" {
			continue
		}
		for _, ch := range label {
			ok := ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_'
			if !ok {
				return fmt.Errorf("包含非法字符 %q", ch)
			}
		}
	}
	return nil
}

func validHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("必须是 http:// 或 https:// 地址")
	}
	return nil
}

// Normalize 填充默认值并规范字段格式。
func (c *Config) Normalize() {
	c.Listen = NormalizeListen(c.Listen)
	c.Token = strings.TrimSpace(c.Token)
	c.APIBase = strings.TrimRight(strings.TrimSpace(c.APIBase), "/")
	if c.Interval <= 0 {
		c.Interval = defaultInterval
	}
	if c.Interval < minInterval {
		c.Interval = minInterval
	}
	if c.Interval > maxInterval {
		c.Interval = maxInterval
	}
	if c.TTL <= 0 {
		c.TTL = defaultTTL
	}
	if c.TTL > maxTTL {
		c.TTL = maxTTL
	}
	c.IPv4.Iface = strings.TrimSpace(c.IPv4.Iface)
	c.IPv4.URL = strings.TrimSpace(c.IPv4.URL)
	c.IPv6.Iface = strings.TrimSpace(c.IPv6.Iface)
	c.IPv6.URL = strings.TrimSpace(c.IPv6.URL)
	for i := range c.Records {
		r := &c.Records[i]
		r.Zone = strings.Trim(strings.ToLower(strings.TrimSpace(r.Zone)), ".")
		r.Name = strings.TrimSpace(r.Name)
		r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
		if r.Type == "" {
			r.Type = "A"
		}
	}
	if c.Records == nil {
		c.Records = []Record{}
	}
}

func (c *Config) Validate() error {
	if c.APIBase != "" {
		if err := validHTTPURL(c.APIBase); err != nil {
			return fmt.Errorf("API 地址无效: %v", err)
		}
	}
	if c.IPv4.URL != "" {
		if err := validHTTPURL(c.IPv4.URL); err != nil {
			return fmt.Errorf("IPv4 获取 URL 无效: %v", err)
		}
	}
	if c.IPv6.URL != "" {
		if err := validHTTPURL(c.IPv6.URL); err != nil {
			return fmt.Errorf("IPv6 获取 URL 无效: %v", err)
		}
	}
	for i, r := range c.Records {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("第 %d 条记录: %v", i+1, err)
		}
	}
	return nil
}

// LoadConfig 读取配置文件；不存在时写入默认配置。
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := DefaultConfig()
		if err := SaveConfig(path, &cfg); err != nil {
			return nil, err
		}
		return &cfg, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	cfg.Normalize()
	return &cfg, nil
}

func SaveConfig(path string, cfg *Config) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
