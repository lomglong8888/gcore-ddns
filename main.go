package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func displayListen(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "0.0.0.0" + addr
	}
	return addr
}

func main() {
	cfgPath := flag.String("c", "config.json", "配置文件路径")
	listen := flag.String("listen", "", "监听地址，覆盖配置文件（例如 9876 或 0.0.0.0:9876）")
	showVer := flag.Bool("v", false, "显示版本号")
	flag.Parse()

	if *showVer {
		fmt.Println("gcore-ddns " + version)
		return
	}

	abs, err := filepath.Abs(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "解析配置路径失败:", err)
		os.Exit(1)
	}
	cfg, err := LoadConfig(abs)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取配置失败:", err)
		os.Exit(1)
	}
	if *listen != "" {
		cfg.Listen = NormalizeListen(*listen)
	}

	app := NewApp(abs, cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go app.Run(ctx)

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           app.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		app.logf("INFO", "gcore-ddns %s 已启动，访问 http://%s ，配置 %s", version, displayListen(cfg.Listen), abs)
		errCh <- srv.ListenAndServe()
	}()

	code := 0
	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.logf("ERROR", "HTTP 服务异常: %v", err)
			code = 1
			stop()
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	app.logf("INFO", "已退出")
	if code != 0 {
		os.Exit(code)
	}
}
