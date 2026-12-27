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
	url        string
	token      string
	debitID    string
	http       *http.Client
	readSecret func(string) (string, error)
}

type updateInfo struct {
	Version   string `json:"version"`
	Force     bool   `json:"force_update"`
	Available bool   `json:"update_available"`
	URL       string `json:"update_url"`
	Notes     string `json:"release_notes"`
}

func (u updateInfo) show() {
	if !u.Available {
		return
	}
	title := "发现新版本"
	if u.Force {
		title = "需要更新版本"
	}
	fmt.Printf("%s %s\n", title, u.Version)
	if u.Notes != "" {
		fmt.Println(u.Notes)
	}
	if u.URL != "" {
		fmt.Println("下载地址", u.URL)
	}
}

type lease struct {
	updateInfo
	Token         string               `json:"token"`
	ServerTime    time.Time            `json:"server_time"`
	Until         time.Time            `json:"valid_until"`
	Heartbeat     int                  `json:"heartbeat"`
	Features      map[string]time.Time `json:"features"`
	Points        int64                `json:"points"`
	Billing       string               `json:"billing_mode"`
	OnlineSeconds int64                `json:"online_seconds"`
	Calendar      *time.Time           `json:"calendar_expires_at"`
}

func (p lease) balance() string {
	var parts []string
	if p.Billing != "time" || p.Points > 0 {
		parts = append(parts, fmt.Sprintf("%d 点", p.Points))
	}
	if p.Calendar != nil && p.Calendar.After(p.ServerTime) {
		parts = append(parts, "自然到期 "+p.Calendar.Local().Format("2006-01-02 15:04:05"))
	}
	if p.OnlineSeconds > 0 {
		parts = append(parts, "剩余在线 "+(time.Duration(p.OnlineSeconds)*time.Second).String())
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ") + " · "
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
	if path == "/point-debits" {
		req.Header.Set("Idempotency-Key", c.debitID)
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

func (c *connection) run(ctx context.Context, identity map[string]string, feature string, once bool) (result error) {
	var information struct {
		updateInfo
		Notice    string `json:"notice"`
		LoginMode string `json:"login_mode"`
	}
	configPath := "/apps/" + url.PathEscape(identity["app_id"]) + "/config?version=" + url.QueryEscape(identity["version"])
	if err := c.send(ctx, "GET", configPath, nil, &information); err != nil {
		return err
	}
	if information.Notice != "" {
		fmt.Println(information.Notice)
	}
	information.show()
	if information.Force && information.Available {
		return &rejection{Code: "UPGRADE_REQUIRED", Message: "请更新软件后再登录"}
	}
	if information.LoginMode == "account" && identity["username"] == "" {
		return errors.New("该应用仅支持账号密码登录，请用 -user 指定账号")
	}
	if information.LoginMode == "card" && identity["username"] != "" {
		return errors.New("该应用仅支持卡密登录，请去掉 -user 参数")
	}
	if c.readSecret != nil {
		field, prompt := "card", "登录卡密"
		if identity["username"] != "" {
			field, prompt = "password", "账号密码"
		}
		secret, err := c.readSecret(prompt)
		if err != nil {
			return err
		}
		identity[field] = secret
	}
	// A required release can go live after startup or between heartbeats.
	defer func() {
		var denied *rejection
		if errors.As(result, &denied) && denied.Code == "UPGRADE_REQUIRED" {
			var latest updateInfo
			if c.send(ctx, "GET", configPath, nil, &latest) == nil {
				latest.show()
			}
		}
	}()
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
	if current.Version != information.Version {
		current.show()
	}
	deadline, err := current.deadline(start, feature)
	if err != nil {
		return err
	}
	checkCtx, cancel := context.WithDeadline(ctx, deadline)
	if c.debitID != "" {
		var debit struct {
			Points int64 `json:"points"`
			Cost   int64 `json:"cost"`
		}
		err = c.send(checkCtx, "POST", "/point-debits", map[string]string{"feature": feature}, &debit)
		if err == nil {
			current.Points = debit.Points
			fmt.Printf("功能消费 %d 点\n", debit.Cost)
		}
	} else {
		var rule struct {
			Cost int64 `json:"cost"`
		}
		err = c.send(checkCtx, "GET", "/sessions/current/features/"+url.PathEscape(feature), nil, &rule)
		if err == nil && rule.Cost > 0 {
			fmt.Printf("功能计价 %d 点/次 · 本次仅验证权限\n", rule.Cost)
		}
	}
	cancel()
	if err != nil {
		return err
	}
	if !time.Now().Before(deadline) {
		return errors.New("许可已到期")
	}
	fmt.Printf("授权通过 · %s · %s剩余许可 %s\n", feature, current.balance(), time.Until(deadline).Round(time.Second))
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
			if renewed.Version != current.Version {
				renewed.show()
			}
			start, current = sent, renewed
			deadline, err = current.deadline(start, feature)
			if err != nil {
				return err
			}
			fmt.Printf("心跳通过 · %s剩余许可 %s\n", current.balance(), time.Until(deadline).Round(time.Second))
			break
		}
	}
}

func readSecret(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Printf("输入%s ", prompt)
		secret, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return string(secret), err
	}
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		return "", errors.New("请在标准输入提供" + prompt)
	}
	return scanner.Text(), nil
}

func run() error {
	server := flag.String("server", "http://127.0.0.1:8080", "iKey 地址")
	app := flag.String("app", "", "应用编号")
	user := flag.String("user", "", "账号，留空表示使用登录卡密")
	version := flag.String("version", "1.0.0", "客户端版本")
	device := flag.String("device", "", "设备标识")
	feature := flag.String("feature", "app.run", "运行所需的功能")
	once := flag.Bool("once", false, "只验证一次并退出")
	debitID := flag.String("debit", "", "执行一次功能扣点，填写本次业务请求编号，重试沿用相同编号")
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
	if *user != "" {
		identity["username"] = *user
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	c := connection{url: strings.TrimRight(*server, "/") + "/api/client/v1", debitID: *debitID, readSecret: readSecret, http: &http.Client{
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
