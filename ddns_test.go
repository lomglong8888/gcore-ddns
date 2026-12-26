package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRecordFQDN(t *testing.T) {
	cases := []struct{ zone, name, want string }{
		{"example.com", "", "example.com"},
		{"example.com", "@", "example.com"},
		{"example.com", "nas", "nas.example.com"},
		{"example.com", "nas.example.com", "nas.example.com"},
		{"Example.COM.", " NAS ", "nas.example.com"},
		{"example.com", "a.b", "a.b.example.com"},
	}
	for _, c := range cases {
		if got := (Record{Zone: c.zone, Name: c.name}).FQDN(); got != c.want {
			t.Errorf("FQDN(%q, %q) = %q, want %q", c.zone, c.name, got, c.want)
		}
	}
}

func TestLogsRingAndClear(t *testing.T) {
	cfg := DefaultConfig()
	app := NewApp(filepath.Join(t.TempDir(), "config.json"), &cfg)
	for i := 0; i < maxLogs+50; i++ {
		app.logf("INFO", "line %d", i)
	}
	logs := app.Status().Logs
	if len(logs) != maxLogs {
		t.Fatalf("logs len = %d, want %d", len(logs), maxLogs)
	}
	if maxLogs != 100 {
		t.Fatalf("maxLogs = %d, want 100", maxLogs)
	}
	if logs[0].Msg != "line 50" || logs[len(logs)-1].Msg != "line 149" {
		t.Fatalf("unexpected ring content: first=%q last=%q", logs[0].Msg, logs[len(logs)-1].Msg)
	}
	app.ClearLogs()
	if got := app.Status().Logs; len(got) != 0 {
		t.Fatalf("after clear len = %d, want 0", len(got))
	}
}

func TestIPv6Selection(t *testing.T) {
	globalOld := net.ParseIP("2409:8a55:1111::1")
	globalNew := net.ParseIP("2409:8a55:2222::1")
	ula := net.ParseIP("fd9d:6a12:2789::1")
	tmp := net.ParseIP("2409:8a55:2222:aaaa::9")

	// 已废弃 / 未完成 DAD / 乐观地址都不可用
	if usableIPv6(ifaceAddr{Flags: ifaFlagDeprecated}) || usableIPv6(ifaceAddr{Flags: ifaFlagTentative}) || usableIPv6(ifaceAddr{Flags: ifaFlagOptimistic}) {
		t.Fatal("deprecated/tentative/optimistic address should be unusable")
	}
	if !usableIPv6(ifaceAddr{}) {
		t.Fatal("normal address should be usable")
	}
	// 旧地址废弃后只剩新地址可用
	if got := pickIPv6([]ifaceAddr{{IP: globalNew}}); !got.Equal(globalNew) {
		t.Fatalf("pick = %v", got)
	}
	// 临时地址排在前面时优先稳定地址
	if got := pickIPv6([]ifaceAddr{{IP: tmp, Flags: ifaFlagTemporary}, {IP: globalNew}}); !got.Equal(globalNew) {
		t.Fatalf("temporary should be deprioritized, got %v", got)
	}
	// 全球单播优先于 ULA，即使 ULA 排在前面
	if got := pickIPv6([]ifaceAddr{{IP: ula}, {IP: globalNew}}); !got.Equal(globalNew) {
		t.Fatalf("global should be preferred over ULA, got %v", got)
	}
	// 只有 ULA 时回退 ULA
	if got := pickIPv6([]ifaceAddr{{IP: ula}}); !got.Equal(ula) {
		t.Fatalf("fallback ULA failed, got %v", got)
	}
	if !isULA(ula) || isULA(globalOld) || isULA(net.ParseIP("192.168.1.1")) {
		t.Fatal("isULA check failed")
	}
}

func TestNormalizeListen(t *testing.T) {
	cases := map[string]string{"": ":9876", "9876": ":9876", " 8080 ": ":8080", ":9876": ":9876", "0.0.0.0:9876": "0.0.0.0:9876", "127.0.0.1:80": "127.0.0.1:80"}
	for in, want := range cases {
		if got := NormalizeListen(in); got != want {
			t.Errorf("NormalizeListen(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConfigNormalizeValidate(t *testing.T) {
	c := Config{Token: "  tok  ", Interval: 3, TTL: 0, Records: []Record{{Zone: "Example.com.", Name: "nas", Type: "a", Enabled: true}}}
	c.Normalize()
	if c.Listen != defaultListen || c.Token != "tok" || c.Interval != minInterval || c.TTL != defaultTTL {
		t.Fatalf("unexpected normalize result: %+v", c)
	}
	if c.Records[0].Zone != "example.com" || c.Records[0].Type != "A" {
		t.Fatalf("record not normalized: %+v", c.Records[0])
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	bad := Config{Records: []Record{{Zone: "example.com", Name: "bad name", Type: "A"}}}
	bad.Normalize()
	if err := bad.Validate(); err == nil {
		t.Fatal("expected validation error for invalid hostname")
	}
	badURL := Config{IPv4: IPSource{Enabled: true, URL: "ftp://x"}}
	badURL.Normalize()
	if err := badURL.Validate(); err == nil {
		t.Fatal("expected validation error for invalid url")
	}
}

func TestGcorePutRRSet(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := NewGcoreClient("tok123", srv.URL+"/")
	if err := c.PutRRSet(context.Background(), "example.com", "nas.example.com", "A", "192.168.1.10", 120); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut || gotPath != "/zones/example.com/nas.example.com/A" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "APIKey tok123" {
		t.Errorf("auth = %q", gotAuth)
	}
	if body["ttl"] != float64(120) {
		t.Errorf("ttl = %v", body["ttl"])
	}
	recs, _ := body["resource_records"].([]any)
	if len(recs) != 1 {
		t.Fatalf("resource_records = %v", body["resource_records"])
	}
	rec := recs[0].(map[string]any)
	content := rec["content"].([]any)
	if len(content) != 1 || content[0] != "192.168.1.10" || rec["enabled"] != true {
		t.Errorf("record = %v", rec)
	}
}

func TestGcoreErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid token"}`))
	}))
	defer srv.Close()
	err := NewGcoreClient("bad", srv.URL).PutRRSet(context.Background(), "example.com", "example.com", "A", "1.2.3.4", 300)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

func TestExtractIP(t *testing.T) {
	cases := []struct {
		body, family, want string
	}{
		{"1.2.3.4\n", "4", "1.2.3.4"},
		{`{"ip":"10.0.0.8","country":"CN"}`, "4", "10.0.0.8"},
		{"your ip is 192.168.1.77 ok", "4", "192.168.1.77"},
		{"2001:db8::8\n", "6", "2001:db8::8"},
		{`{"origin":"2408:8207:1234::1"}`, "6", "2408:8207:1234::1"},
		{"time 12:00:00 ip 2001:db8::1", "6", "2001:db8::1"},
		{"no address here 12:00:00", "6", ""},
		{"no address here", "4", ""},
	}
	for _, c := range cases {
		if got := extractIP(c.body, c.family); got != c.want {
			t.Errorf("extractIP(%q, %s) = %q, want %q", c.body, c.family, got, c.want)
		}
	}
}

func TestDetectIPFromURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v6" {
			_, _ = w.Write([]byte("2001:db8::66"))
			return
		}
		_, _ = w.Write([]byte(`{"ip":"10.1.2.3"}`))
	}))
	defer srv.Close()
	ip, err := DetectIP(context.Background(), IPSource{Enabled: true, URL: srv.URL + "/v4"}, "4")
	if err != nil || ip != "10.1.2.3" {
		t.Fatalf("ip=%q err=%v", ip, err)
	}
	ip, err = DetectIP(context.Background(), IPSource{Enabled: true, URL: srv.URL + "/v6"}, "6")
	if err != nil || ip != "2001:db8::66" {
		t.Fatalf("ip=%q err=%v", ip, err)
	}
}

func TestAppCheckFlow(t *testing.T) {
	var mu sync.Mutex
	var puts []string
	gcoreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body putRRSetBody
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		puts = append(puts, r.URL.Path+"="+body.ResourceRecords[0].Content[0])
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer gcoreSrv.Close()

	var currentIP atomic.Value
	currentIP.Store("192.168.1.50")
	ipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(currentIP.Load().(string)))
	}))
	defer ipSrv.Close()

	cfg := Config{
		Token:   "tok",
		APIBase: gcoreSrv.URL,
		IPv4:    IPSource{Enabled: true, URL: ipSrv.URL},
		Records: []Record{
			{Zone: "example.com", Name: "nas", Type: "A", Enabled: true},
			{Zone: "example.com", Name: "@", Type: "A", Enabled: true},
			{Zone: "example.com", Name: "v6", Type: "AAAA", Enabled: true},
		},
	}
	cfg.Normalize()
	app := NewApp(filepath.Join(t.TempDir(), "config.json"), &cfg)
	ctx := context.Background()

	app.check(ctx, false)
	mu.Lock()
	got := append([]string(nil), puts...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("first check puts = %v", got)
	}
	if got[0] != "/zones/example.com/nas.example.com/A=192.168.1.50" || got[1] != "/zones/example.com/example.com/A=192.168.1.50" {
		t.Fatalf("first check puts = %v", got)
	}
	st := app.Status()
	if !st.Records[0].Synced || !st.Records[1].Synced || st.Records[2].Synced {
		t.Fatalf("records synced = %+v", st.Records)
	}

	// 地址未变化时不重复调用 API。
	app.check(ctx, false)
	mu.Lock()
	if len(puts) != 2 {
		t.Fatalf("unchanged ip should not put again, puts = %v", puts)
	}
	mu.Unlock()

	// 地址变化后重新更新。
	currentIP.Store("192.168.1.99")
	app.check(ctx, false)
	mu.Lock()
	if len(puts) != 4 || puts[2] != "/zones/example.com/nas.example.com/A=192.168.1.99" {
		t.Fatalf("after ip change puts = %v", puts)
	}
	mu.Unlock()
	if !app.Status().Records[0].Synced {
		t.Fatal("record should be synced after ip change")
	}

	// 强制更新会无条件写入。
	app.check(ctx, true)
	mu.Lock()
	if len(puts) != 6 {
		t.Fatalf("force check puts = %v", puts)
	}
	mu.Unlock()
}
