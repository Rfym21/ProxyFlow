package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rfym21/ProxyFlow/internal/api"
	"github.com/rfym21/ProxyFlow/internal/config"
	"github.com/rfym21/ProxyFlow/internal/pool"
	"github.com/rfym21/ProxyFlow/internal/server"
	"github.com/rfym21/ProxyFlow/internal/storage"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "init", "migrate-legacy":
			return initialize(args[0], args[1:])
		case "configure":
			return configure(args[1:])
		case "healthcheck":
			return healthcheck(args[1:])
		case "help", "--help", "-h":
			printHelp()
			return nil
		}
	}
	flags := flag.NewFlagSet("proxyflow", flag.ContinueOnError)
	path := flags.String("db", config.DatabasePath(), "SQLite path (otherwise PROXY_DB or data/proxyflow.db)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	db, err := storage.Open(*path)
	if err != nil {
		return err
	}
	cfg, _, err := db.Settings()
	if err != nil {
		db.Close()
		if err == sql.ErrNoRows {
			return fmt.Errorf("数据库尚未初始化；请先运行 proxyflow init（无公开初始化接口）")
		}
		return err
	}
	if err = cfg.Validate(); err != nil {
		db.Close()
		return fmt.Errorf("invalid stored settings: %w", err)
	}
	proxyPool, err := pool.NewPoolWithOptions(pool.Options{ExistingStore: db, PersistedSettings: true})
	if err != nil {
		return err
	}
	proxyServer := server.NewServer(proxyPool, time.Duration(cfg.RequestTimeoutSeconds)*time.Second, cfg.MaxIdleConns, cfg.MaxIdleConnsPerHost, cfg.MaxRetryCount, cfg.AuthUsername, cfg.AuthPassword, cfg.AccessLog)
	var apiServer *api.Server
	apiErrors := make(chan error, 1)
	if cfg.APIEnabled {
		apiServer = api.NewServer(proxyPool, cfg.APIKey, cfg.CheckURL, cfg.CheckRetry)
		apiServer.SetRuntimeSettings(cfg)
		go func() {
			if err := apiServer.Start(cfg.APIPort); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, context.Canceled) {
				apiErrors <- fmt.Errorf("API listener: %w", err)
				proxyServer.Shutdown()
			}
		}()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			proxyServer.Shutdown()
		case <-stopped:
		}
	}()
	log.Printf("ProxyFlow: SQLite=%s, proxy=:%s, API enabled=%v", db.Path, cfg.ProxyPort, cfg.APIEnabled)
	proxyErr := proxyServer.Start(cfg.ProxyPort)
	close(stopped)
	if apiServer != nil {
		if err = apiServer.Shutdown(); err != nil {
			log.Printf("关闭 API: %v", err)
		}
	}
	proxyServer.Shutdown()
	proxyPool.Close()
	select {
	case err := <-apiErrors:
		return err
	default:
	}
	if proxyErr != nil && !errors.Is(proxyErr, net.ErrClosed) {
		return fmt.Errorf("proxy listener: %w", proxyErr)
	}
	return nil
}
func printHelp() {
	fmt.Println("proxyflow init [--settings FILE] [--db FILE]\nproxyflow migrate-legacy --legacy-env FILE [--db FILE]\nproxyflow [--db FILE]\nproxyflow configure --settings FILE [--db FILE]\nproxyflow healthcheck [--check-proxy] [--db FILE]\n仅 PROXY_DB 是运行配置环境变量。其余设置保存在 SQLite。初始化生成的密钥仅写入私有引导文件。")
}
