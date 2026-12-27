package platform

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func cardRow(t *testing.T, actor testUser, code string) object {
	t.Helper()
	page := actor.post(console+"/cards/search", object{"codes": []string{strings.ToLower(code), code}})
	if page["total"] != float64(1) || strings.Contains(fmt.Sprint(page), code) {
		t.Fatal("expected one masked result")
	}
	return page["items"].([]any)[0].(object)
}

func batchCodes(actor testUser, batch any) []any {
	return actor.post(console+"/cards/copy", object{"all": true, "filters": object{"batch_id": fmt.Sprint(batch)}})["codes"].([]any)
}

func TestLoginModeFlow(t *testing.T) {
	_, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"code": "studio", "name": "软件", "policy": object{"register": true, "trial_seconds": 600}})
	p := app["policy"].(object)
	if p["login_mode"] != "both" {
		t.Fatal("legacy create")
	}
	id := app["id"]
	path := fmt.Sprint(console, "/apps/", id)
	account := object{"app_id": "studio", "username": "demo", "password": pass, "device": "PC", "version": "1.0.0"}
	user := admin.post(console+"/users", object{"app_id": id, "username": "demo", "password": pass, "features": object{"app.run": 240}})
	single := admin.post(console+"/plans", object{"kind": "single", "app_id": id, "name": "月卡", "price": 200, "features": object{"app.run": 2592000}})
	recharge := admin.post(console+"/plans", object{"kind": "recharge", "app_id": id, "name": "充值", "price": 100, "features": object{"app.run": 240}})
	_, cards := admin.issue(single["id"], 2, "")
	batch, credits := admin.issue(recharge["id"], 1, "")
	card := object{"app_id": "studio", "card": cards[0], "device": "PC", "version": "1.0.0"}
	a, k := admin, admin
	a.token = admin.post(clientAPI+"/sessions", account)["token"].(string)
	first := admin.post(clientAPI+"/sessions", card)
	k.token = first["token"].(string)
	beat := clientAPI + "/sessions/current/heartbeat"
	p["login_mode"] = "card"
	impact := admin.post(path+"/billing-preview", p)
	for _, key := range []string{"affected_users", "affected_sessions", "affected_plans", "affected_cards"} {
		if impact[key] != float64(1) {
			t.Fatalf("%s impact: %v", key, impact)
		}
	}
	admin.want(200, "PUT", path, app, "")
	delete(p, "login_mode")
	admin.want(200, "PUT", path, app, "")
	cfg := admin.get(clientAPI + "/apps/studio/config")
	if cfg["login_mode"] != "card" || cfg["register"] != false || cfg["trial_seconds"] != float64(0) {
		t.Fatal("login-only configuration", cfg)
	}
	a.want(401, "POST", beat, nil, "")
	k.post(beat, nil)
	for _, endpoint := range []string{"/sessions", "/accounts", "/accounts/unbind", "/accounts/trial", "/accounts/password"} {
		admin.want(403, "POST", clientAPI+endpoint, account, "")
	}
	admin.want(403, "POST", clientAPI+"/redemptions/preview", object{"code": credits[0], "app_id": "studio", "device": "pc"}, "")
	admin.want(403, "POST", fmt.Sprint(console, "/users/", user["id"], "/redemptions"), object{"code": credits[0]}, "")
	admin.want(403, "POST", fmt.Sprint(console, "/users/", user["id"]), object{"action": "unbind", "reason": "暂停中"}, "")
	admin.want(403, "POST", console+"/users", object{"app_id": id, "username": "new", "password": pass}, "")
	admin.want(403, "POST", console+"/quotes", object{"plan_id": recharge["id"], "quantity": 1}, "")
	if len(admin.list("plans?enabled=1")) != 1 || len(batchCodes(admin, batch["batch_id"])) != 0 {
		t.Fatal("paused inventory")
	}
	p["login_mode"] = "account"
	admin.want(200, "PUT", path, app, "")
	k.want(401, "POST", beat, nil, "")
	admin.want(403, "POST", clientAPI+"/sessions", card, "")
	admin.want(403, "POST", clientAPI+"/accounts/unbind", card, "")
	admin.want(403, "POST", fmt.Sprint(console, "/users/", cardRow(t, admin, cards[0])["subject_id"]), object{"action": "unbind", "reason": "暂停中"}, "")
	admin.want(403, "POST", console+"/plans", single, "")
	admin.post(clientAPI+"/sessions", account)
	p["login_mode"] = "both"
	impact = admin.post(path+"/billing-preview", p)
	for _, key := range []string{"resumed_users", "resumed_plans", "resumed_cards"} {
		if impact[key] != float64(1) || impact["affected_sessions"] != float64(0) {
			t.Fatalf("%s restoration: %v", key, impact)
		}
	}
	admin.want(200, "PUT", path, app, "")
	again := admin.post(clientAPI+"/sessions", card)
	cfg = admin.get(clientAPI + "/apps/studio/config")
	if cfg["register"] != true || cfg["trial_seconds"] != float64(600) || again["calendar_expires_at"] != first["calendar_expires_at"] || len(admin.list("plans?enabled=1")) != 2 || len(batchCodes(admin, batch["batch_id"])) != 1 {
		t.Fatal("login mode switch lost existing benefits or stock")
	}
}

func TestCardDeliveryMigrationAndLifetime(t *testing.T) {
	s, admin, _ := setup(t)
	ctx := context.Background()
	app := admin.post(console+"/apps", object{"code": "cards", "name": "库存", "policy": object{"login_mode": "card"}})
	plan := admin.post(console+"/plans", object{"kind": "single", "app_id": app["id"], "name": "小时卡", "price": 100, "features": object{"app.run": 3600}})
	req := object{"plan_id": plan["id"], "quantity": 3}
	req["version"] = admin.post(console+"/quotes", req)["version"]
	batch := admin.post(console+"/batches", req)["batch_id"]
	if len(admin.list("cards?taken=new")) != 3 {
		t.Fatal("fresh stock")
	}
	if _, err := s.db.Exec(ctx, "UPDATE batches SET created_at=now()-interval '3 days',download_until=now()-interval '2 days'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, "UPDATE cards SET created_at=now()-interval '3 days'"); err != nil {
		t.Fatal(err)
	}
	if err := s.maintain(ctx); err != nil {
		t.Fatal(err)
	}
	rows := admin.list("cards?order=asc")
	firstID := rows[0].(object)["id"]
	result := admin.post(fmt.Sprint(console, "/cards/", firstID, "/copy"), nil)
	first := result["codes"].([]any)[0].(string)
	if len(result["codes"].([]any)) != 1 || len(admin.list("cards?taken=new")) != 2 || cardRow(t, admin, first)["taken_by"] != "root" {
		t.Fatal("partial delivery")
	}
	all := batchCodes(admin, batch)
	if len(all) != 3 || all[0] != first {
		t.Fatal("copy order")
	}
	admin.post(clientAPI+"/sessions", object{"app_id": "cards", "card": first, "device": "one"})
	legacy := s.cipher.Seal(nil, nil, []byte(fmt.Sprintf("%s\r\n%s\r\n%s\r\n", all[2], all[0], all[1])), []byte(fmt.Sprint("B", batch)))
	if _, err := s.db.Exec(ctx, "UPDATE batches SET delivery=$1", legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, "UPDATE cards SET delivery=NULL"); err != nil {
		t.Fatal(err)
	}
	if err := MigrateDeliveries(ctx, s.db, base64.StdEncoding.EncodeToString(make([]byte, 32))); err != nil {
		t.Fatal(err)
	}
	if remaining := batchCodes(admin, batch); len(remaining) != 2 || remaining[0] != all[1] || remaining[1] != all[2] {
		t.Fatal("legacy delivery mapping")
	}
	if _, err := s.db.Exec(ctx, "UPDATE cards SET delivery=NULL WHERE status='new'"); err != nil {
		t.Fatal(err)
	}
	if len(admin.list("cards?taken=missing")) != 2 || len(batchCodes(admin, batch)) != 0 {
		t.Fatal("legacy stock without file")
	}
	row := cardRow(t, admin, all[1].(string))
	replaced := admin.post(fmt.Sprint(console, "/cards/", row["id"], "/void"), object{"reason": "遗失", "replace": true})
	if len(batchCodes(admin, replaced["batch_id"])) != 1 {
		t.Fatal("missing replacement")
	}
	var leaked bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM audit WHERE details LIKE $1)
	    OR EXISTS(SELECT FROM requests WHERE result::text LIKE $1) OR EXISTS(SELECT FROM job_items WHERE result::text LIKE $1)`, "%"+first+"%").Scan(&leaked)
	if err != nil || leaked {
		t.Fatal("plaintext persisted in request history", err)
	}
}

func TestCardAccessLifecycle(t *testing.T) {
	s, admin, _ := setup(t)
	app := admin.post(console+"/apps", object{"code": "meter", "name": "计时"})
	plan := admin.post(console+"/plans", object{"kind": "single", "app_id": app["id"], "name": "计时卡", "price": 100, "online_seconds": 120})
	batch, codes := admin.issue(plan["id"], 2, "")
	login := object{"app_id": "meter", "card": codes[0], "device": "PC"}
	id := cardRow(t, admin, codes[0])["id"]
	path := fmt.Sprint(console, "/cards/", id, "/")
	reason := object{"reason": "售后"}
	admin.post(path+"freeze", reason)
	admin.want(403, "POST", clientAPI+"/sessions", login, "")
	if len(batchCodes(admin, batch["batch_id"])) != 1 {
		t.Fatal("frozen card was delivered")
	}
	admin.post(path+"unfreeze", reason)
	live := admin
	live.token = admin.post(clientAPI+"/sessions", login)["token"].(string)
	row := cardRow(t, admin, codes[0])
	if row["has_delivery"] != false || row["access_kind"] != "online_time" {
		t.Fatal("card activation")
	}
	ctx := context.Background()
	if _, err := s.db.Exec(ctx, `UPDATE subjects SET meter_at=now()-interval '20 seconds'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, `UPDATE sessions SET created_at=now()-interval '10 seconds'`); err != nil {
		t.Fatal(err)
	}
	info := admin.post(console+"/cards/preview", object{"action": "freeze", "ids": []any{id}})
	if info["online"] != float64(1) || info["activated"] != float64(1) {
		t.Fatal("missing active impact", info)
	}
	admin.post(path+"freeze", reason)
	live.want(401, "POST", clientAPI+"/sessions/current/heartbeat", nil, "")
	live.want(401, "GET", clientAPI+"/sessions/current/features/app.run", nil, "")
	admin.want(403, "POST", clientAPI+"/sessions", login, "")
	var stored, projected int64
	err := s.db.QueryRow(ctx, `SELECT u.online_us,b.remaining_us FROM subjects u JOIN subject_balances b ON b.subject_id=u.id`).Scan(&stored, &projected)
	if err != nil || stored != projected || stored > 110000000 || stored <= 0 {
		t.Fatal("usage not settled at freeze", err, stored, projected)
	}
	admin.account(row["subject_id"].(float64), object{"action": "freeze"})
	admin.post(path+"unfreeze", reason)
	admin.want(403, "POST", clientAPI+"/sessions", login, "")
	admin.account(row["subject_id"].(float64), object{"action": "unfreeze"})
	live.token = admin.post(clientAPI+"/sessions", login)["token"].(string)
	admin.post(path+"void", reason)
	live.want(401, "POST", clientAPI+"/sessions/current/heartbeat", nil, "")
	admin.want(403, "POST", clientAPI+"/sessions", login, "")
	admin.want(409, "POST", path+"unfreeze", reason, "")
	admin.post(path+"delete", reason)
	if len(admin.list("cards?deleted=1")) != 1 || len(admin.list("cards")) != 1 || len(admin.list("redemptions")) != 1 {
		t.Fatal("missing historical activation")
	}
	check := admin.post(console+"/funds/reconcile", nil)
	if len(check["card_errors"].([]any)) != 0 || len(check["batch_errors"].([]any)) != 0 {
		t.Fatal("reconciliation", check)
	}
}

func TestCardPreviewJobAndRestart(t *testing.T) {
	s, admin, _ := setup(t)
	app := admin.post(console+"/apps", object{"code": "jobs", "name": "任务"})
	plan := admin.post(console+"/plans", object{"kind": "single", "app_id": app["id"], "name": "月卡", "price": 100, "features": object{"app.run": 2592000}})
	batch, codes := admin.issue(plan["id"], 62, "")
	exclude := cardRow(t, admin, codes[0])["id"]
	in := object{"resource": "cards", "action": "freeze", "reason": "检查库存", "all": true, "exclude": []any{exclude}, "expected": 61, "filters": object{"batch_id": fmt.Sprint(batch["batch_id"])}}
	preview := console + "/cards/preview"
	in["version"] = admin.post(preview, in)["version"]
	admin.post(console+"/cards/copy", object{"codes": []string{codes[1]}, "all": true})
	admin.want(409, "POST", console+"/jobs", in, "")
	delete(in, "version")
	in["version"] = admin.post(preview, in)["version"]
	job := admin.want(200, "POST", console+"/jobs", in, "same-bulk-job").value
	if admin.want(200, "POST", console+"/jobs", in, "same-bulk-job").value["id"] != job["id"] {
		t.Fatal("duplicate job")
	}
	admin.post(clientAPI+"/sessions", object{"app_id": "jobs", "device": "one", "card": codes[60]})
	ctx := context.Background()
	if ok, err := s.runChunk(ctx); err != nil || !ok {
		t.Fatal("first chunk", err)
	}
	restarted := &Server{db: s.db, cipher: s.cipher}
	if ok, err := restarted.runChunk(ctx); err != nil || !ok {
		t.Fatal("second chunk", err)
	}
	status := admin.list("jobs")[0].(object)
	if status["failed"] != float64(1) || status["done"] != float64(61) || cardRow(t, admin, codes[0])["frozen"] != false || cardRow(t, admin, codes[60])["frozen"] != false {
		t.Fatal("job changed its targets", status)
	}
	for _, action := range []string{"unfreeze", "replace", "delete"} {
		request := object{"resource": "cards", "action": action, "all": true, "codes": codes[:3], "reason": "测试"}
		p := admin.post(preview, request)
		if action == "unfreeze" && (p["eligible"] != float64(2) || p["total"] != float64(3)) {
			t.Fatal("skip preview", p)
		}
		request["version"] = p["version"]
		result := admin.post(console+"/jobs", request)
		if ok, err := restarted.runChunk(ctx); err != nil || !ok {
			t.Fatal(action, err)
		}
		if action == "replace" && len(admin.list(fmt.Sprint("batches?job_id=", result["id"]))) != 3 {
			t.Fatal("replacement batches")
		}
	}
	if len(admin.list("cards?deleted=1")) != 3 {
		t.Fatal("bulk delete")
	}
}

func TestCardAgentScopeAndTransfer(t *testing.T) {
	s, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"code": "sales", "name": "销售"})
	plan := admin.post(console+"/plans", object{"kind": "single", "app_id": app["id"], "name": "日卡", "price": 100, "features": object{"app.run": 86400}})
	in := object{"username": "seller", "password": pass, "apps": []any{app["id"]}, "permissions": []string{"issue", "cards", "users", "card_delete"}}
	id := admin.post(console+"/agents", in)["id"]
	other := admin.post(console+"/agents", object{"username": "other", "password": pass, "apps": []any{app["id"]}, "permissions": []string{"issue"}})
	admin.post(console+"/funds", object{"agent_id": id, "amount": 300, "reason": "进货"})
	agent := admin.login("seller", pass)
	_, codes := agent.issue(plan["id"], 2, "")
	cid := cardRow(t, agent, codes[0])["id"]
	path := fmt.Sprint(console, "/cards/", cid, "/")
	reason := object{"reason": "售后"}
	agent.want(403, "POST", path+"freeze", reason, "")
	sibling := admin.login("other", pass)
	sibling.want(400, "POST", console+"/cards/copy", object{"ids": []any{cid}}, "")
	admin.post(clientAPI+"/sessions", object{"app_id": "sales", "device": "PC", "card": codes[0]})
	agent.want(403, "POST", path+"delete", reason, "")
	in["permissions"] = []string{"issue", "cards", "users", "card_freeze", "card_delete", "card_void_active"}
	in["password"] = ""
	admin.want(200, "PUT", fmt.Sprint(console, "/agents/", id), in, "")
	agent.post(path+"freeze", reason)
	agent.post(path+"unfreeze", reason)
	ctx := context.Background()
	export := agent.post(console+"/jobs", object{"resource": "cards", "action": "export", "ids": []any{cid}})
	if ok, err := s.runChunk(ctx); !ok || err != nil {
		t.Fatal("agent export", err)
	}
	file := fmt.Sprint(console, "/jobs/", export["id"], "/download")
	if !strings.Contains(agent.want(200, "GET", file, nil, "").raw, "subject_id") {
		t.Fatal("missing in-scope grant")
	}
	uid := cardRow(t, agent, codes[0])["subject_id"].(float64)
	admin.account(uid, object{"action": "transfer", "agent_id": other["id"]})
	agent.want(403, "POST", path+"freeze", reason, "")
	agent.want(403, "POST", path+"delete", reason, "")
	if cardRow(t, agent, codes[0])["subject_id"] != nil {
		t.Fatal("transferred subject exposed")
	}
	agent.want(400, "GET", file, nil, "")

	// Revoke a permission between the confirmation and the first worker run.
	job := object{"resource": "cards", "action": "freeze", "all": true, "reason": "暂停交付"}
	preview := agent.post(console+"/cards/preview", job)
	if preview["eligible"] != float64(1) {
		t.Fatal("user moved out of scope", preview)
	}
	job["version"] = preview["version"]
	jobID := agent.post(console+"/jobs", job)["id"]
	in["permissions"] = []string{"issue"}
	admin.want(200, "PUT", fmt.Sprint(console, "/agents/", id), in, "")
	if ok, err := s.runChunk(ctx); !ok || err != nil || agent.list("jobs")[0].(object)["failed"] != float64(1) {
		t.Fatal("permission not rechecked by worker", err)
	}
	in["permissions"] = []string{"card_freeze"}
	admin.want(200, "PUT", fmt.Sprint(console, "/agents/", id), in, "")
	agent.post(fmt.Sprint(console, "/jobs/", jobID, "/retry"), nil)
	if ok, err := s.runChunk(ctx); !ok || err != nil || !cardRow(t, agent, codes[1])["frozen"].(bool) {
		t.Fatal("retry with independent freeze permission", err)
	}
	agent.want(403, "POST", console+"/cards/copy", object{"all": true}, "")
}

func TestWalletCardDeletionAndMaskedExport(t *testing.T) {
	s, admin, pass := setup(t)
	admin.post(console+"/agents", object{"username": "agent", "password": pass})
	agent := admin.login("agent", pass)
	plan := admin.post(console+"/plans", object{"kind": "wallet", "name": "代理充值", "wallet_value": 3000})
	_, first := admin.issue(plan["id"], 1, "")
	_, second := admin.issue(plan["id"], 2, "")
	codes := append(first, second...)
	selection := object{"all": true, "codes": codes, "action": "copy"}
	selection["version"] = admin.post(console+"/cards/preview", selection)["version"]
	delete(selection, "action")
	if copied := admin.post(console+"/cards/copy", selection)["codes"].([]any); len(copied) != 3 || copied[0] != first[0] || copied[2] != second[1] {
		t.Fatal("cross-batch delivery")
	}
	admin.want(409, "POST", console+"/cards/copy", selection, "")
	job := object{"resource": "cards", "action": "export", "all": true, "codes": codes}
	job["version"] = admin.post(console+"/cards/preview", job)["version"]
	jobID := admin.post(console+"/jobs", job)["id"]
	id := cardRow(t, admin, first[0])["id"]
	path := fmt.Sprint(console, "/cards/", id, "/")
	reason := object{"reason": "核查"}
	admin.post(path+"freeze", reason)
	redeem := object{"card": first[0]}
	agent.want(403, "POST", console+"/funds/redeem", redeem, "")
	if ok, err := s.runChunk(context.Background()); !ok || err != nil {
		t.Fatal("export", err)
	}
	csv := admin.want(200, "GET", fmt.Sprint(console, "/jobs/", jobID, "/download"), nil, "").raw
	if strings.Count(csv, "\n") != 3 || admin.list("jobs")[0].(object)["failed"] != float64(1) {
		t.Fatal("export did not respect the confirmed state")
	}
	for _, code := range second {
		if strings.Contains(csv, code) || !strings.Contains(csv, code[len(code)-6:]) {
			t.Fatal("expected only the masked tail in the CSV")
		}
	}
	admin.post(path+"unfreeze", reason)
	agent.post(console+"/funds/redeem", redeem)
	admin.post(path+"delete", reason)
	agent.want(409, "POST", console+"/funds/redeem", redeem, "")
	if agent.get(console + "/me")["actor"].(object)["balance"] != float64(3000) || len(admin.list("redemptions")) != 1 || len(agent.list("ledger")) != 1 {
		t.Fatal("deletion changed the wallet or redemption history")
	}
	check := admin.post(console+"/funds/reconcile", nil)
	for _, key := range []string{"card_errors", "batch_errors", "wallet_errors"} {
		if len(check[key].([]any)) != 0 {
			t.Fatal("reconciliation", check)
		}
	}
}

func TestConcurrentCardUseAndVoid(t *testing.T) {
	_, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"code": "race", "name": "并发"})
	plan := admin.post(console+"/plans", object{"kind": "single", "app_id": app["id"], "name": "登录", "price": 100, "features": object{"app.run": 86400}})
	_, keys := admin.issue(plan["id"], 2, "")
	identity := object{"app_id": "race", "device": "PC", "card": keys[0]}
	pair := admin.pair(clientAPI+"/sessions", identity, identity)
	assertPair(t, pair, 2)
	if pair[0].value["calendar_expires_at"] != pair[1].value["calendar_expires_at"] || len(admin.list("redemptions")) != 1 {
		t.Fatal("simultaneous activation duplicated the grant")
	}
	race := func(code, path string, body object) bool {
		t.Helper()
		row := cardRow(t, admin, code)
		var use, void reply
		var group sync.WaitGroup
		group.Go(func() {
			use = admin.call("POST", clientAPI+path, body, "")
		})
		group.Go(func() {
			void = admin.call("POST", fmt.Sprint(console, "/cards/", row["id"], "/void"), object{"reason": "并发作废", "revision": row["revision"]}, "")
		})
		group.Wait()
		if !((use.status == 200 && void.status == 409) || (use.status == 403 && void.status == 200)) {
			t.Fatal("expected exactly one winner", use.status, void.status)
		}
		return use.status == 200
	}
	identity["card"] = keys[1]
	activated := race(keys[1], "/sessions", identity)
	if (cardRow(t, admin, keys[1])["status"] == "used") != activated || (len(admin.list("redemptions")) == 2) != activated {
		t.Fatal("activation raced with void")
	}
	credit := admin.post(console+"/plans", object{"kind": "recharge", "app_id": app["id"], "name": "充值", "price": 100, "points": 10})
	_, codes := admin.issue(credit["id"], 1, "")
	row := cardRow(t, admin, codes[0])
	user := admin.post(console+"/users", object{"app_id": app["id"], "username": "user", "password": pass})
	credited := race(codes[0], "/redemptions", object{"app_id": "race", "device": "one", "username": "user", "password": pass, "code": codes[0]})
	admin.post(fmt.Sprint(console, "/cards/", row["id"], "/delete"), object{"reason": "清理"})
	balance := admin.get(fmt.Sprint(console, "/users/", user["id"]))["points"]
	if (balance == float64(10)) != credited {
		t.Fatal("redemption balance changed after deletion")
	}
}
