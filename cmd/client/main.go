// Command client demonstrates online startup, feature authorization and heartbeat
// renewal in a desktop application. Credentials and tokens live only in memory.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"golang.org/x/term"
)

type connection struct {
	url   string
	token string
	http  *http.Client
}

type lease struct {
	Token      string               `json:"token"`
	ServerTime time.Time            `json:"server_time"`
	Until      time.Time            `json:"valid_until"`
	Heartbeat  int                  `json:"heartbeat"`
	Features   map[string]time.Time `json:"features"`
	Points     int64                `json:"points"`
}

type rejection struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *rejection) Error() string { return e.Code + " " + e.Message }
func (c *connection) send(ctx context.Context, method, path string, body, out any) error {
	var input io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, input)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 500 || res.StatusCode == 429 {
		return fmt.Errorf("服务暂不可用 HTTP %d", res.StatusCode)
	}
	if res.StatusCode != 200 {
		denied := &rejection{Code: res.Status}
		_ = decoder.Decode(denied)
		return denied
	}
	if out == nil {
		return nil
	}
	return decoder.Decode(out)
}

func (c *connection) close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = c.send(ctx, "DELETE", "/sessions/current", nil, nil)
}

// Anchor the lease to request start on the local monotonic clock. Network time
// consumes lease lifetime and local wall-clock adjustments cannot extend it.
func (p lease) deadline(start time.Time, feature string) (time.Time, error) {
	if p.ServerTime.IsZero() || p.Heartbeat <= 0 {
		return time.Time{}, errors.New("服务端许可格式有误")
	}
	until := p.Until
	for _, code := range []string{"app.run", feature} {
		expires := p.Features[code]
		if !expires.After(p.ServerTime) {
			return time.Time{}, fmt.Errorf("FEATURE_DENIED %s 未获授权或已到期", code)
		}
		if expires.Before(until) {
			until = expires
		}
	}
	end := start.Add(until.Sub(p.ServerTime))
	if !end.After(time.Now()) {
		return time.Time{}, errors.New("许可已到期")
	}
	return end, nil
}

func (c *connection) run(ctx context.Context, identity map[string]string, feature string, once bool) error {
	var information struct {
		Notice string `json:"notice"`
	}
	if err := c.send(ctx, "GET", "/apps/"+url.PathEscape(identity["app_id"])+"/config", nil, &information); err != nil {
		return err
	}
	if information.Notice != "" {
		fmt.Println(information.Notice)
	}
	var current lease
	start := time.Now()
	if err := c.send(ctx, "POST", "/sessions", identity, &current); err != nil {
		return err
	}
	clear(identity)
	if current.Token == "" {
		return errors.New("登录响应缺少会话令牌")
	}
	c.token = current.Token
	defer c.close()
	deadline, err := current.deadline(start, feature)
	if err != nil {
		return err
	}
	checkCtx, cancel := context.WithDeadline(ctx, deadline)
	err = c.send(checkCtx, "GET", "/sessions/current/features/"+url.PathEscape(feature), nil, nil)
	cancel()
	if err != nil {
		return err
	}
	if !time.Now().Before(deadline) {
		return errors.New("许可已到期")
	}
	fmt.Printf("授权通过 · %s · %d 点 · 剩余许可 %s\n", feature, current.Points, time.Until(deadline).Round(time.Second))
	if once {
		return nil
	}

	for {
		interval := time.Duration(float64(time.Second) * float64(current.Heartbeat) * (0.9 + rand.Float64()*0.1))
		next := time.Until(start.Add(interval))
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(min(next, time.Until(deadline))):
			}
			if !time.Now().Before(deadline) {
				return errors.New("许可到期，停止运行")
			}
			renewCtx, cancel := context.WithDeadline(ctx, deadline)
			var renewed lease
			sent := time.Now()
			err = c.send(renewCtx, "POST", "/sessions/current/heartbeat", nil, &renewed)
			cancel()
			if ctx.Err() != nil {
				return nil
			}
			if !time.Now().Before(deadline) {
				return errors.New("许可到期，停止运行")
			}
			var denied *rejection
			if errors.As(err, &denied) {
				return denied
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "连接中断，在当前许可期内重试")
				next = 2 * time.Second
				continue
			}
			start, current = sent, renewed
			deadline, err = current.deadline(start, feature)
			if err != nil {
				return err
			}
			fmt.Printf("心跳通过 · %d 点 · 剩余许可 %s\n", current.Points, time.Until(deadline).Round(time.Second))
			break
		}
	}
}

func run() error {
	server := flag.String("server", "http://127.0.0.1:8080", "iKey 地址")
	app := flag.String("app", "", "应用编号")
	user := flag.String("user", "", "账号，留空表示使用单卡")
	version := flag.String("version", "1.0.0", "客户端版本")
	device := flag.String("device", "", "设备标识")
	feature := flag.String("feature", "app.run", "运行所需的功能")
	once := flag.Bool("once", false, "只验证一次并退出")
	flag.Parse()
	target, err := url.Parse(*server)
	if err != nil || target.Host == "" || target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return errors.New("服务地址无效")
	}
	local := target.Hostname() == "localhost" || net.ParseIP(target.Hostname()).IsLoopback()
	if target.Scheme != "https" && !(local && target.Scheme == "http") {
		return errors.New("远程连接需要 HTTPS")
	}
	if *app == "" || *device == "" {
		return errors.New("请填写 -app 和 -device")
	}
	identity := map[string]string{"app_id": *app, "device": *device, "version": *version}
	field, prompt := "card", "单卡卡密"
	if *user != "" {
		identity["username"] = *user
		field, prompt = "password", "账号密码"
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Printf("输入%s ", prompt)
		secret, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		identity[field] = string(secret)
	} else {
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() {
			return errors.New("请在标准输入提供" + prompt)
		}
		identity[field] = scanner.Text()
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	c := connection{url: strings.TrimRight(*server, "/") + "/api/client/v1", http: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	return c.run(ctx, identity, *feature, *once)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
