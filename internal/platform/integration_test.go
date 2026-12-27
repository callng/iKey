package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ikey/internal/store"
)

const (
	console   = "/api/console/v1"
	clientAPI = "/api/client/v1"
)

type testUser struct {
	t     *testing.T
	base  string
	http  *http.Client
	csrf  string
	token string
}

type reply struct {
	status int
	value  object
	raw    string
	err    error
}

func (u testUser) call(method, path string, body any, key string) reply {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(method, u.base+path, bytes.NewReader(b))
	if err != nil {
		return reply{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", u.csrf)
	if u.token != "" {
		req.Header.Set("Authorization", "Bearer "+u.token)
	}
	if key == "" {
		key = randomCode(12)
	}
	req.Header.Set("Idempotency-Key", key)
	res, err := u.http.Do(req)
	if err != nil {
		return reply{err: err}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	out := reply{status: res.StatusCode, raw: string(data), err: err}
	json.Unmarshal(data, &out.value)
	return out
}

func (u testUser) want(code int, method, path string, body any, key string) reply {
	u.t.Helper()
	res := u.call(method, path, body, key)
	if res.err != nil || res.status != code {
		u.t.Fatalf("%s %s: want %d got %d, %v %s", method, path, code, res.status, res.err, res.raw)
	}
	return res
}

func (u testUser) post(path string, body any) object {
	u.t.Helper()
	return u.want(200, "POST", path, body, "").value
}

func (u testUser) get(path string) object {
	u.t.Helper()
	return u.want(200, "GET", path, nil, "").value
}

func (u testUser) list(resource string) []any {
	u.t.Helper()
	return u.get(console + "/lists/" + resource)["items"].([]any)
}

func (u testUser) login(name, pass string) testUser {
	u.t.Helper()
	jar, _ := cookiejar.New(nil)
	u.http = &http.Client{Jar: jar, Timeout: time.Second * 15}
	u.csrf = u.post(console+"/login", object{"username": name, "password": pass})["csrf"].(string)
	return u
}

func (u testUser) pair(path string, a, b any) []reply {
	var wg sync.WaitGroup
	result := make([]reply, 2)
	for i, v := range []any{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); result[i] = u.call("POST", path, v, "") }()
	}
	wg.Wait()
	return result
}

func assertPair(t *testing.T, replies []reply, successes int) {
	t.Helper()
	count := 0
	for _, reply := range replies {
		if reply.status == 200 {
			count++
		} else if reply.status != 409 {
			t.Fatalf("unexpected concurrent response %d %s", reply.status, reply.raw)
		}
	}
	if count != successes {
		t.Fatalf("expected %d successful requests got %d", successes, count)
	}
}

func (u testUser) issue(plan any, n int, key string) (object, []string) {
	u.t.Helper()
	request := object{"plan_id": plan, "quantity": n}
	request["version"] = u.post(console+"/quotes", request)["version"]
	batch := u.want(200, "POST", console+"/batches", request, key).value
	if key != "" {
		same := u.want(200, "POST", console+"/batches", request, key).value
		if batch["batch_id"] != same["batch_id"] {
			u.t.Fatal("batch retry created a second order")
		}
		request["quantity"] = n + 1
		u.want(409, "POST", console+"/batches", request, key)
	}
	file := u.want(200, "GET", fmt.Sprint(console, "/batches/", batch["batch_id"], "/download"), nil, "")
	cards := strings.Fields(file.raw)
	if len(cards) != n {
		u.t.Fatalf("batch size %d want %d", len(cards), n)
	}
	return batch, cards
}

func setup(t *testing.T) (*Server, testUser, string) {
	t.Helper()
	ctx := context.Background()
	uri := os.Getenv("IKEY_TEST_DATABASE_URL")
	if uri == "" {
		t.Skip("set IKEY_TEST_DATABASE_URL to run real PostgreSQL tests")
	}
	cfg, err := pgxpool.ParseConfig(uri)
	if err != nil {
		t.Fatal(err)
	}
	root, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_" + strings.ToLower(randomCode(10))
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
		root.Close()
	})
	testCfg := cfg.Copy()
	testCfg.ConnConfig.RuntimeParams["search_path"] = schema
	testCfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for range 2 {
		if err = store.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	pass := randomCode(16)
	if err = CreateAdmin(ctx, pool, "root", pass); err != nil {
		t.Fatal(err)
	}
	srv, err := New(pool, base64.StdEncoding.EncodeToString(make([]byte, 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(srv.Router(nil, nil))
	t.Cleanup(httpServer.Close)
	user := testUser{t: t, base: httpServer.URL, http: httpServer.Client()}
	return srv, user.login("root", pass), pass
}

func (u testUser) account(id float64, cmd object) {
	u.t.Helper()
	cmd["reason"] = "测试操作"
	u.post(fmt.Sprint(console, "/users/", id), cmd)
}

func currentReport(u testUser, app float64) object {
	u.t.Helper()
	from := time.Now().UTC().AddDate(0, 0, -6).Format(time.RFC3339)
	to := time.Now().UTC().AddDate(0, 0, 1).Format(time.RFC3339)
	return u.get(fmt.Sprintf("%s/reports?app_id=%.0f&from=%s&to=%s", console, app, from, to))
}

func TestAuthorizationAndCards(t *testing.T) {
	s, admin, pass := setup(t)
	policy := object{"register": true, "devices": 1, "costs": object{"report.export": 3}, "trial_seconds": 600,
		"gift_points": 10, "version": "2.0.0", "force_update": true, "unbind_points": 1, "unbind_seconds": 30}
	app := admin.post(console+"/apps", object{"code": "alpha", "name": "甲", "policy": policy})["id"].(float64)
	other := admin.post(console+"/apps", object{"code": "beta", "name": "乙", "policy": policy})["id"].(float64)
	unauth := admin
	unauth.csrf = ""
	unauth.want(403, "POST", console+"/users", object{}, "")
	if admin.get(clientAPI + "/apps/alpha/config")["version"] != "2.0.0" {
		t.Fatal("version")
	}
	auth := object{"app_id": "alpha", "username": "test", "password": pass, "device": "PC-1", "version": "1.0.0"}
	admin.want(403, "POST", clientAPI+"/accounts", auth, "")
	auth["version"] = "2.0.0"
	id := admin.post(clientAPI+"/accounts", auth)["id"].(float64)
	admin.post(console+"/users", object{"app_id": other, "username": "test", "password": pass, "features": object{"app.run": 120}})
	admin.want(403, "POST", clientAPI+"/sessions", auth, "")
	admin.post(clientAPI+"/accounts/trial", auth)
	admin.want(409, "POST", clientAPI+"/accounts/trial", auth, "")
	user := admin
	session := user.post(clientAPI+"/sessions", auth)
	user.token = session["token"].(string)
	exportPath := clientAPI + "/sessions/current/features/report.export"
	user.want(403, "GET", exportPath, nil, "")
	admin.account(id, object{"action": "grant", "feature": "report.export", "expires_at": time.Now().Add(time.Hour)})
	user.get(exportPath)
	charge := object{"feature": "report.export"}
	for range 2 {
		if user.want(200, "POST", clientAPI+"/point-debits", charge, "same-payment").value["points"] != float64(7) {
			t.Fatal("point debit repeated")
		}
	}
	dataPath := clientAPI + "/sessions/current/data"
	user.want(200, "PUT", dataPath, object{"data": "sample"}, "")
	if user.get(dataPath)["data"] != "sample" {
		t.Fatal("data round trip")
	}
	admin.account(id, object{"action": "revoke", "feature": "report.export"})
	beat := clientAPI + "/sessions/current/heartbeat"
	if len(user.post(beat, nil)["features"].(object)) != 1 {
		t.Fatal("feature revocation")
	}
	auth["device"] = "PC-2"
	user.want(403, "POST", clientAPI+"/sessions", auth, "")
	user.post(clientAPI+"/accounts/unbind", auth)
	user.want(401, "POST", beat, nil, "")
	user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
	old := user
	user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
	old.want(401, "POST", beat, nil, "")
	admin.account(id, object{"action": "freeze"})
	user.want(401, "POST", beat, nil, "")
	user.want(403, "POST", clientAPI+"/sessions", auth, "")
	admin.account(id, object{"action": "unfreeze"})
	user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
	sid := admin.list("sessions")[0].(object)["id"]
	admin.want(200, "DELETE", fmt.Sprint(console, "/sessions/", sid), nil, "")
	user.want(401, "POST", beat, nil, "")
	rule := admin.post(console+"/denylist", object{"app_id": app, "kind": "device", "value": "PC-2", "reason": "test"})
	user.want(403, "POST", clientAPI+"/sessions", auth, "")
	admin.want(200, "DELETE", fmt.Sprint(console, "/denylist/", rule["id"]), nil, "")

	plan := admin.post(console+"/plans", object{"name": "月卡", "kind": "recharge", "app_id": app, "price": 3000, "features": object{"app.run": 2592000}})
	_, codes := admin.issue(plan["id"], 3, "repeat-batch")
	redeemPath := clientAPI + "/redemptions"
	req := func(code string) object {
		return object{"app_id": "alpha", "device": "PC-2", "version": "2.0.0", "username": "test", "password": pass, "code": code}
	}
	before, _ := time.Parse(time.RFC3339, user.post(clientAPI+"/sessions", auth)["features"].(object)["app.run"].(string))
	assertPair(t, user.pair(redeemPath, req(codes[0]), req(codes[1])), 2)
	after, _ := time.Parse(time.RFC3339, user.post(clientAPI+"/sessions", auth)["features"].(object)["app.run"].(string))
	if after.Sub(before) != 60*24*time.Hour {
		t.Fatalf("two renewals gave %v", after.Sub(before))
	}
	second := req(codes[2])
	second["username"] = "second"
	admin.post(console+"/users", object{"app_id": app, "username": "second", "password": pass})
	assertPair(t, user.pair(redeemPath, req(codes[2]), second), 1)

	single := admin.post(console+"/plans", object{"name": "单卡", "kind": "single", "app_id": app, "price": 500, "features": object{"app.run": 7200}})
	_, keys := admin.issue(single["id"], 2, "")
	input := object{"app_id": "alpha", "device": "PC-1", "version": "2.0.0", "card": keys[0]}
	start := user.post(clientAPI+"/sessions", input)["features"].(object)["app.run"]
	if user.post(clientAPI+"/sessions", input)["features"].(object)["app.run"] != start {
		t.Fatal("single card renewed twice")
	}
	unused := admin.list("cards?status=new")[0].(object)
	admin.post(fmt.Sprint(console, "/cards/", unused["id"], "/void"), object{"replace": true, "reason": "补发"})
	input["card"] = keys[1]
	user.want(403, "POST", clientAPI+"/sessions", input, "")
	if currentReport(admin, app)["used"] != float64(4) {
		t.Fatal("wrong count")
	}
	admin.get(fmt.Sprint(console, "/users/", id))
	for _, resource := range []string{"users", "apps", "plans", "agents", "cards", "batches", "redemptions", "sessions", "ledger", "audit", "denylist", "jobs"} {
		admin.list(resource)
	}
	if _, err := s.db.Exec(context.Background(), "UPDATE sessions SET valid_until=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if len(admin.list("sessions")) != 0 {
		t.Fatal("expired session still online")
	}
}

func TestWalletScopeAndJobs(t *testing.T) {
	s, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"code": "alpha", "name": "甲", "policy": object{"register": true}})["id"].(float64)
	admin.post(console+"/apps", object{"code": "beta", "name": "乙"})
	plan := admin.post(console+"/plans", object{"name": "月卡", "kind": "recharge", "app_id": app, "price": 3000, "features": object{"app.run": 2592000}})
	create := func(who testUser, name string, parent any, rate int, share bool) float64 {
		return who.post(console+"/agents", object{"username": name, "password": pass, "apps": []any{app}, "permissions": agentPermissions,
			"rate_bp": rate, "parent_id": parent, "share_margin": share})["id"].(float64)
	}
	top := create(admin, "parent", 0, 7000, true)
	upper := admin.login("parent", pass)
	child := create(upper, "child", top, 8000, false)
	other := create(upper, "sibling", top, 8000, false)
	a := admin.login("child", pass)
	b := admin.login("sibling", pass)
	if len(a.list("apps")) != 1 || len(upper.list("agents")) != 2 {
		t.Fatal("agent scope")
	}
	a.list("plans")
	upper.get(console + "/me")
	upper.want(200, "GET", fmt.Sprint(console, "/agents/tree?parent_id=", top), nil, "")
	deposit := admin.post(console+"/funds", object{"agent_id": top, "amount": 20000, "reason": "测试"})
	admin.post(console+"/funds/reverse", object{"ref": deposit["ref"], "reason": "冲正"})
	admin.want(409, "POST", console+"/funds/reverse", object{"ref": deposit["ref"], "reason": "重复冲正"}, "")
	admin.post(console+"/funds", object{"agent_id": top, "amount": 10000, "reason": "预付"})
	upper.post(console+"/funds", object{"agent_id": child, "amount": 10000, "reason": "划拨"})
	a.want(403, "POST", console+"/funds", object{"agent_id": other, "amount": 500, "reason": "越级"}, "")
	if a.get(console + "/me")["actor"].(object)["balance"] != float64(10000) {
		t.Fatal("transfer")
	}
	order := object{"plan_id": plan["id"], "quantity": 4}
	quote := a.post(console+"/quotes", order)
	if quote["total"] != float64(9600) {
		t.Fatal("pricing", quote)
	}
	order["version"] = quote["version"]
	result := a.pair(console+"/batches", order, order)
	assertPair(t, result, 1)
	var batch any
	for _, resp := range result {
		if resp.status == 200 {
			batch = resp.value["batch_id"]
		}
	}
	path := fmt.Sprint(console, "/batches/", batch, "/download")
	b.want(403, "GET", path, nil, "")
	cards := strings.Fields(a.want(200, "GET", path, nil, "").raw)
	if len(cards) != 4 || len(b.list("cards")) > 0 || len(a.list("cards")) != 4 {
		t.Fatal("card isolation")
	}
	if a.get(console + "/me")["actor"].(object)["balance"] != float64(400) {
		t.Fatal("wallet balance")
	}
	if upper.get(console + "/me")["actor"].(object)["balance"] != float64(1200) {
		t.Fatal("margin")
	}
	wallet := admin.post(console+"/plans", object{"name": "代理充值", "kind": "wallet", "wallet_value": 10000})
	_, codes := admin.issue(wallet["id"], 1, "")
	for range 2 {
		a.want(200, "POST", console+"/funds/redeem", object{"card": codes[0]}, "wallet-replay")
	}
	b.want(409, "POST", console+"/funds/redeem", object{"card": codes[0]}, "")
	if a.get(console + "/me")["actor"].(object)["balance"] != float64(10400) {
		t.Fatal("wallet retry")
	}
	admin.post(console+"/funds", object{"agent_id": other, "amount": 3000, "reason": "备货"})
	_, otherCodes := b.issue(plan["id"], 1, "retry-agent-issue")
	uid := admin.post(console+"/users", object{"app_id": app, "username": "test", "password": pass})["id"].(float64)
	for _, card := range []string{cards[0], otherCodes[0]} {
		admin.post(clientAPI+"/redemptions", object{"app_id": "alpha", "device": "A", "username": "test", "password": pass, "code": card})
	}
	if len(a.list("users")) != 1 || len(b.list("users")) != 0 || len(b.list("redemptions")) != 1 {
		t.Fatal("service agent changed")
	}
	b.want(403, "GET", fmt.Sprint(console, "/users/", uid), nil, "")
	if currentReport(a, app)["spent"] != float64(9600) {
		t.Fatal("report scope")
	}
	check := admin.post(console+"/funds/reconcile", nil)
	for _, key := range []string{"wallet_errors", "card_errors", "batch_errors"} {
		if len(check[key].([]any)) != 0 {
			t.Fatal("reconciliation", check)
		}
	}
	ctx := context.Background()
	a.want(409, "POST", console+"/jobs", object{"resource": "cards", "action": "void", "all": true, "expected": 3}, "")
	job := a.post(console+"/jobs", object{"resource": "cards", "action": "void", "all": true})
	if ok, err := s.runChunk(ctx); !ok || err != nil {
		t.Fatal(err)
	}
	info := a.list("jobs")[0].(object)
	if info["done"] != float64(4) || info["failed"] != float64(1) {
		t.Fatal("job status", info)
	}
	jobPath := fmt.Sprint(console, "/jobs/", job["id"])
	a.want(200, "GET", jobPath+"/failures", nil, "")
	a.post(jobPath+"/retry", nil)
	if _, err := s.runChunk(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO subjects(app_id,username) SELECT $1,'batch'||i FROM generate_series(1,75)i`, int64(app)); err != nil {
		t.Fatal(err)
	}
	export := admin.post(console+"/jobs", object{"resource": "users", "action": "export", "all": true, "filters": object{"q": "batch"}})
	if _, err := s.runChunk(ctx); err != nil {
		t.Fatal(err)
	}
	admin.post(console+"/users", object{"app_id": app, "username": "batch-extra", "password": pass})
	restarted := &Server{db: s.db, cipher: s.cipher}
	if _, err := restarted.runChunk(ctx); err != nil {
		t.Fatal(err)
	}
	path = console + "/jobs/" + strconv.Itoa(int(export["id"].(float64))) + "/download"
	csv := admin.want(200, "GET", path, nil, "").raw
	if strings.Count(csv, "\n") != 76 || strings.Contains(csv, "batch-extra") {
		t.Fatal("scope or progress changed")
	}
	admin.want(409, "POST", fmt.Sprint(console, "/batches/", batch, "/reverse"), object{"reason": "已使用订单"}, "")
	// The sibling's one-card purchase also contributed 300 cents to the parent.
	beforeRefund := upper.get(console + "/me")["actor"].(object)["balance"]
	if beforeRefund != float64(1500) {
		t.Fatal("unexpected margin before refund", beforeRefund)
	}
	unused, _ := a.issue(plan["id"], 2, "")
	plan["price"] = 4000
	admin.want(200, "PUT", fmt.Sprint(console, "/plans/", plan["id"]), plan, "")
	reverse := fmt.Sprint(console, "/batches/", unused["batch_id"], "/reverse")
	for range 2 {
		admin.want(200, "POST", reverse, object{"reason": "原价退还"}, "return-batch")
	}
	if a.get(console + "/me")["actor"].(object)["balance"] != float64(10400) || upper.get(console + "/me")["actor"].(object)["balance"] != beforeRefund {
		t.Fatal("refund diverged from original purchase or margin")
	}
	check = admin.post(console+"/funds/reconcile", nil)
	if len(check["batch_errors"].([]any)) > 0 {
		t.Fatal("reversed batch failed reconciliation")
	}
	if err := s.maintain(ctx); err != nil {
		t.Fatal(err)
	}
}
