package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"time"
)

const (
	version = "1.0.0"
	maxLogs = 100
)

type LogEntry struct {
	Time  time.Time `json:"time"`
	Level string    `json:"level"`
	Msg   string    `json:"msg"`
}

type RecordState struct {
	LastIP   string    `json:"last_ip"`
	LastTime time.Time `json:"last_time"`
	OK       bool      `json:"ok"`
	Err      string    `json:"err"`
}

type App struct {
	cfgPath string

	cfgMu sync.RWMutex
	cfg   Config

	stateMu   sync.RWMutex
	checking  bool
	startAt   time.Time
	lastCheck time.Time
	nextCheck time.Time
	ipv4      string
	ipv4Err   string
	ipv6      string
	ipv6Err   string
	recState  map[string]RecordState

	logMu sync.Mutex
	logs  []LogEntry
	out   *log.Logger

	reqCh chan bool
}

func NewApp(cfgPath string, cfg *Config) *App {
	return &App{
		cfgPath:  cfgPath,
		cfg:      *cfg,
		startAt:  time.Now(),
		recState: map[string]RecordState{},
		out:      log.New(os.Stdout, "", log.LstdFlags),
		reqCh:    make(chan bool, 1),
	}
}

func (a *App) logf(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	entry := LogEntry{Time: time.Now(), Level: level, Msg: msg}
	a.logMu.Lock()
	a.logs = append(a.logs, entry)
	if len(a.logs) > maxLogs {
		a.logs = append(a.logs[:0], a.logs[len(a.logs)-maxLogs:]...)
	}
	a.out.Printf("[%s] %s", level, msg)
	a.logMu.Unlock()
}

// ClearLogs 清空内存日志缓冲（日志只存在内存中，不落盘）。
func (a *App) ClearLogs() {
	a.logMu.Lock()
	a.logs = nil
	a.logMu.Unlock()
}

func (a *App) config() Config {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	c := a.cfg
	c.Records = append([]Record(nil), a.cfg.Records...)
	return c
}

func (a *App) setConfig(c Config) {
	a.cfgMu.Lock()
	a.cfg = c
	a.cfgMu.Unlock()
}

// Trigger 通知调度循环立即执行一次检查；force 为 true 时忽略 IP 缓存强制写入。
func (a *App) Trigger(force bool) bool {
	select {
	case a.reqCh <- force:
		return true
	default:
		return false
	}
}

// Run 启动调度循环：启动时先检查一次，之后按间隔检查，并响应 Trigger。
func (a *App) Run(ctx context.Context) {
	a.check(ctx, false)
	for {
		timer := time.NewTimer(time.Duration(a.config().Interval) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case force := <-a.reqCh:
			timer.Stop()
			a.check(ctx, force)
		case <-timer.C:
			a.check(ctx, false)
		}
	}
}

func recKey(r Record) string {
	return r.Zone + "|" + r.FQDN() + "|" + r.Type
}

func (a *App) recStateGet(key string) RecordState {
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	return a.recState[key]
}

func (a *App) recStateSet(key string, st RecordState) {
	a.stateMu.Lock()
	a.recState[key] = st
	a.stateMu.Unlock()
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// check 获取当前地址并同步需要变更的记录。
func (a *App) check(ctx context.Context, force bool) {
	a.stateMu.Lock()
	if a.checking {
		a.stateMu.Unlock()
		return
	}
	a.checking = true
	a.stateMu.Unlock()

	cfg := a.config()
	var (
		ip4, ip6   string
		err4, err6 error
		wg         sync.WaitGroup
	)
	if cfg.IPv4.Enabled {
		wg.Add(1)
		go func() { defer wg.Done(); ip4, err4 = DetectIP(ctx, cfg.IPv4, "4") }()
	}
	if cfg.IPv6.Enabled {
		wg.Add(1)
		go func() { defer wg.Done(); ip6, err6 = DetectIP(ctx, cfg.IPv6, "6") }()
	}
	wg.Wait()

	a.stateMu.Lock()
	a.ipv4, a.ipv4Err, a.ipv6, a.ipv6Err = ip4, errText(err4), ip6, errText(err6)
	a.stateMu.Unlock()

	if !cfg.IPv4.Enabled && !cfg.IPv6.Enabled {
		a.logf("WARN", "IPv4 与 IPv6 均未启用，跳过检查")
	} else {
		if err4 != nil {
			a.logf("ERROR", "获取 IPv4 失败: %v", err4)
		}
		if err6 != nil {
			a.logf("ERROR", "获取 IPv6 失败: %v", err6)
		}
		a.logf("INFO", "当前地址 IPv4=%s IPv6=%s", dash(ip4), dash(ip6))
	}

	client := NewGcoreClient(cfg.Token, cfg.APIBase)
	for _, r := range cfg.Records {
		if !r.Enabled {
			continue
		}
		var (
			ip     string
			famErr error
		)
		switch r.Type {
		case "A":
			if !cfg.IPv4.Enabled {
				continue
			}
			ip, famErr = ip4, err4
		case "AAAA":
			if !cfg.IPv6.Enabled {
				continue
			}
			ip, famErr = ip6, err6
		default:
			continue
		}
		key := recKey(r)
		prev := a.recStateGet(key)
		if ip == "" {
			msg := "未获取到 IP 地址"
			if famErr != nil {
				msg = famErr.Error()
			}
			a.recStateSet(key, RecordState{LastIP: prev.LastIP, LastTime: prev.LastTime, Err: msg})
			continue
		}
		if !force && prev.OK && prev.LastIP == ip {
			continue
		}
		fqdn := r.FQDN()
		if err := client.PutRRSet(ctx, r.Zone, fqdn, r.Type, ip, cfg.TTL); err != nil {
			a.recStateSet(key, RecordState{LastIP: prev.LastIP, LastTime: prev.LastTime, Err: err.Error()})
			a.logf("ERROR", "更新失败 %s %s → %s: %v", fqdn, r.Type, ip, err)
			continue
		}
		now := time.Now()
		a.recStateSet(key, RecordState{LastIP: ip, LastTime: now, OK: true})
		a.logf("OK", "更新成功 %s %s → %s (TTL %d)", fqdn, r.Type, ip, cfg.TTL)
	}

	now := time.Now()
	a.stateMu.Lock()
	a.checking = false
	a.lastCheck = now
	a.nextCheck = now.Add(time.Duration(cfg.Interval) * time.Second)
	a.stateMu.Unlock()
}

type RecordView struct {
	Zone      string      `json:"zone"`
	Name      string      `json:"name"`
	FQDN      string      `json:"fqdn"`
	Type      string      `json:"type"`
	Enabled   bool        `json:"enabled"`
	CurrentIP string      `json:"current_ip"`
	State     RecordState `json:"state"`
	Synced    bool        `json:"synced"`
}

type StatusView struct {
	Version     string       `json:"version"`
	Listen      string       `json:"listen"`
	StartAt     time.Time    `json:"start_at"`
	Now         time.Time    `json:"now"`
	Checking    bool         `json:"checking"`
	LastCheck   time.Time    `json:"last_check"`
	NextCheck   time.Time    `json:"next_check"`
	Interval    int          `json:"interval"`
	IPv4        string       `json:"ipv4"`
	IPv4Err     string       `json:"ipv4_err"`
	IPv6        string       `json:"ipv6"`
	IPv6Err     string       `json:"ipv6_err"`
	IPv4Enabled bool         `json:"ipv4_enabled"`
	IPv6Enabled bool         `json:"ipv6_enabled"`
	Records     []RecordView `json:"records"`
	Ifaces      []IfaceInfo  `json:"ifaces"`
	Logs        []LogEntry   `json:"logs"`
}

func (a *App) Status() StatusView {
	cfg := a.config()
	a.stateMu.RLock()
	v := StatusView{
		Version:     version,
		Listen:      cfg.Listen,
		StartAt:     a.startAt,
		Now:         time.Now(),
		Checking:    a.checking,
		LastCheck:   a.lastCheck,
		NextCheck:   a.nextCheck,
		Interval:    cfg.Interval,
		IPv4:        a.ipv4,
		IPv4Err:     a.ipv4Err,
		IPv6:        a.ipv6,
		IPv6Err:     a.ipv6Err,
		IPv4Enabled: cfg.IPv4.Enabled,
		IPv6Enabled: cfg.IPv6.Enabled,
		Records:     []RecordView{},
	}
	a.stateMu.RUnlock()

	for _, r := range cfg.Records {
		rv := RecordView{Zone: r.Zone, Name: r.Name, FQDN: r.FQDN(), Type: r.Type, Enabled: r.Enabled}
		rv.State = a.recStateGet(recKey(r))
		if r.Type == "A" {
			rv.CurrentIP = v.IPv4
		} else {
			rv.CurrentIP = v.IPv6
		}
		rv.Synced = r.Enabled && rv.State.OK && rv.State.LastIP != "" && rv.State.LastIP == rv.CurrentIP
		v.Records = append(v.Records, rv)
	}
	v.Ifaces = ListIfaces()
	a.logMu.Lock()
	v.Logs = append([]LogEntry{}, a.logs...)
	a.logMu.Unlock()
	return v
}
