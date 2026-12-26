package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultAPIBase = "https://api.gcore.com/dns/v2"

// GcoreClient 是 Gcore DNS API v2 的最小客户端。
type GcoreClient struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
}

func NewGcoreClient(token, base string) *GcoreClient {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = defaultAPIBase
	}
	return &GcoreClient{
		Token:   strings.TrimSpace(token),
		BaseURL: base,
		HTTP:    &http.Client{Timeout: 15 * time.Second},
	}
}

type gcoreResourceRecord struct {
	Content []string `json:"content"`
	Enabled bool     `json:"enabled"`
}

type putRRSetBody struct {
	TTL             int                   `json:"ttl"`
	ResourceRecords []gcoreResourceRecord `json:"resource_records"`
}

func (c *GcoreClient) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	if c.Token == "" {
		return nil, errors.New("未配置 API Token")
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "APIKey "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return nil, fmt.Errorf("gcore 返回 HTTP %d: %s", resp.StatusCode, msg)
	}
	return data, nil
}

// PutRRSet 创建或覆盖一条 RRset（PUT /zones/{zone}/{fqdn}/{type}）。
func (c *GcoreClient) PutRRSet(ctx context.Context, zone, fqdn, rtype, ip string, ttl int) error {
	if ttl <= 0 {
		ttl = defaultTTL
	}
	path := "/zones/" + url.PathEscape(zone) + "/" + url.PathEscape(fqdn) + "/" + url.PathEscape(rtype)
	body := putRRSetBody{
		TTL:             ttl,
		ResourceRecords: []gcoreResourceRecord{{Content: []string{ip}, Enabled: true}},
	}
	_, err := c.do(ctx, http.MethodPut, path, body)
	return err
}

// Test 校验 Token 与 API 地址是否可用。
func (c *GcoreClient) Test(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/zones?limit=1", nil)
	return err
}
