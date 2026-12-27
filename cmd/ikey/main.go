package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	"ikey/api"
	"ikey/internal/platform"
	"ikey/internal/store"
	"ikey/web"
)

type configuration struct {
	Redis          string   `yaml:"redis_url"`
	TrustedProxies []string `yaml:"trusted_proxies"`
	Listen         string   `yaml:"listen"`
	Database       string   `yaml:"database_url"`
	DeliveryKey    string   `yaml:"delivery_key"`
	Cert           string   `yaml:"tls_cert"`
	PrivateKey     string   `yaml:"tls_key"`
	Secure         bool     `yaml:"secure_cookie"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println("ikey init | migrate | admin <用户名> | serve\nIKEY_CONFIG 指定配置文件路径，默认 config.yaml")
		return nil
	}
	filename := os.Getenv("IKEY_CONFIG")
	if filename == "" {
		filename = "config.yaml"
	}
	cfg := configuration{Listen: "127.0.0.1:8080"}
	if args[0] == "init" {
		cfg.Database = "postgres://ikey@127.0.0.1:5432/ikey?sslmode=disable"
		key := make([]byte, 32)
		rand.Read(key)
		cfg.DeliveryKey = base64.StdEncoding.EncodeToString(key)
		f, err := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer f.Close()
		if err = yaml.NewEncoder(f).Encode(cfg); err != nil {
			return err
		}
		log.Printf("已创建 %s。配置数据库连接，保管好交付密钥。", filename)
		return nil
	}
	data, err := os.ReadFile(filename)
	if err == nil {
		decoder := yaml.NewDecoder(strings.NewReader(string(data)))
		decoder.KnownFields(true)
		if err = decoder.Decode(&cfg); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if uri := os.Getenv("IKEY_REDIS_URL"); uri != "" {
		cfg.Redis = uri
	}
	if db := os.Getenv("IKEY_DATABASE_URL"); db != "" {
		cfg.Database = db
	}
	if key := os.Getenv("IKEY_DELIVERY_KEY"); key != "" {
		cfg.DeliveryKey = key
	}
	if addr := os.Getenv("IKEY_LISTEN"); addr != "" {
		cfg.Listen = addr
	}
	if cfg.Database == "" {
		return errors.New("请先通过 ikey init 创建配置或设置 IKEY_DATABASE_URL")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	opts, err := pgxpool.ParseConfig(cfg.Database)
	if err != nil {
		return errors.New("数据库连接配置格式有误")
	}
	if opts.MaxConns < 2 {
		return errors.New("迁移和服务至少需要 2 个数据库连接")
	}
	opts.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, opts)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err = store.Migrate(ctx, pool); err != nil {
		return err
	}
	if args[0] == "migrate" || args[0] == "serve" {
		if err := platform.MigrateDeliveries(ctx, pool, cfg.DeliveryKey); err != nil {
			return fmt.Errorf("迁移卡密交付文件: %w", err)
		}
	}
	switch args[0] {
	case "migrate":
		return nil
	case "admin":
		if len(args) != 2 {
			return errors.New("请指定用户名，示例 ikey admin admin")
		}
		password, err := readPassword()
		if err != nil {
			return err
		}
		if err = platform.CreateAdmin(ctx, pool, args[1], password); err != nil {
			return err
		}
		log.Print("管理员创建成功")
		return nil
	case "serve":
		return serve(ctx, pool, cfg)
	default:
		return errors.New("未知命令，使用 ikey help 查看用法")
	}
}

func readPassword() (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print("设置管理员密码（至少 8 字节） ")
		data, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return string(data), err
	}
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		return "", errors.New("请从标准输入提供密码")
	}
	return scanner.Text(), nil
}

func serve(ctx context.Context, pool *pgxpool.Pool, cfg configuration) error {
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return err
	}
	if _, err = strconv.Atoi(port); err != nil {
		return err
	}
	tls := cfg.Cert != "" && cfg.PrivateKey != ""
	if (cfg.Cert == "") != (cfg.PrivateKey == "") {
		return errors.New("TLS 证书和私钥需要同时配置")
	}
	if !tls && !cfg.Secure && host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return errors.New("公网监听请配置 TLS，或在 HTTPS 反向代理后启用 secure_cookie")
	}
	app, err := platform.New(pool, cfg.DeliveryKey, cfg.Secure || tls)
	if err != nil {
		return err
	}
	closeRedis, err := app.ConfigureRedis(cfg.Redis)
	if err != nil {
		return err
	}
	defer closeRedis()
	router := app.Router(web.Assets(), api.Specification)
	if err = router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return errors.New("trusted_proxies 需为 IP 或 CIDR 列表")
	}
	server := http.Server{Addr: cfg.Listen, Handler: router,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10}
	worker, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); app.Work(worker) }()
	defer func() { cancel(); <-done }()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, end := context.WithTimeout(context.Background(), 15*time.Second)
		defer end()
		server.Shutdown(shutdown)
	}()
	scheme := "http"
	if tls {
		scheme = "https"
	}
	log.Printf("iKey %s://%s", scheme, cfg.Listen)
	if tls {
		err = server.ListenAndServeTLS(cfg.Cert, cfg.PrivateKey)
	} else {
		err = server.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		<-shutdownDone
		return nil
	}
	return err
}
