package platform

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReleaseLifecycle(t *testing.T) {
	_, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"code": "desktop", "name": "客户端", "policy": object{"billing_mode": "points", "sessions": 2}})
	other := admin.post(console+"/apps", object{"code": "mobile", "name": "独立应用"})
	path := fmt.Sprint(console, "/apps/", app["id"])
	releases := path + "/releases"
	config := clientAPI + "/apps/desktop/config?version=1.2.0"
	admin.post(console+"/users", object{"app_id": app["id"], "username": "tester", "password": pass})
	auth := object{"app_id": "desktop", "username": "tester", "device": "one", "password": pass, "version": "1.2.0"}
	user := admin
	user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
	auth["device"] = "two"
	admin.post(clientAPI+"/sessions", auth)
	release := object{"version": "1.0.0", "update_url": "https://example.org/client", "release_notes": "首次发布"}
	first := admin.post(releases+"/publish", release)["id"]
	release["version"] = "1.3.0"
	release["release_notes"] = "修复导出"
	preview := admin.post(releases+"/preview", release)
	if preview["affected_users"] != float64(1) || preview["current_id"] != first {
		t.Fatal(preview)
	}
	second := admin.post(releases+"/publish", release)["id"]
	release["version"] = "1.3.0-rc.1"
	admin.want(409, "POST", releases+"/preview", release, "")
	release["version"] = "invalid"
	admin.want(400, "POST", releases+"/preview", release, "")
	beat := clientAPI + "/sessions/current/heartbeat"
	if update := user.post(beat, nil); update["update_available"] != true || update["release_notes"] != "修复导出" {
		t.Fatal(update)
	}
	release["version"] = "1.10.0"
	draft := admin.post(releases, release)["id"]
	release["revision"] = 1
	release["force_update"] = true
	draftPath := fmt.Sprint(releases, "/", draft)
	admin.want(200, "PUT", draftPath, release, "")
	admin.want(409, "PUT", draftPath, release, "")
	release["draft_id"] = draft
	admin.want(409, "POST", releases+"/preview", release, "")
	if admin.get(config)["version"] != "1.3.0" {
		t.Fatal("draft visible")
	}
	release["revision"] = 2
	release["current_id"] = first
	admin.want(409, "POST", releases+"/publish", release, "")
	release["current_id"] = second
	for range 2 {
		if got := admin.want(200, "POST", releases+"/publish", release, "repeat-publish").value["id"]; got != draft {
			t.Fatalf("unexpected id %v", got)
		}
	}
	admin.want(200, "PUT", path, app, "")
	if c := admin.get(config); c["version"] != "1.10.0" || c["force_update"] != true {
		t.Fatal(c)
	}
	if denied := user.want(403, "POST", beat, nil, "").value; denied["code"] != "UPGRADE_REQUIRED" {
		t.Fatal(denied)
	}
	user.want(403, "POST", clientAPI+"/sessions", auth, "")
	otherPath := fmt.Sprint(console, "/apps/", other["id"], "/releases/", first, "/rollback")
	admin.want(404, "POST", otherPath, object{}, "")
	admin.post(fmt.Sprint(releases, "/", second, "/rollback"), object{"current_id": draft})
	if user.post(beat, nil)["force_update"] != false {
		t.Fatal("rollback failed")
	}
	var history []object
	if err := json.Unmarshal([]byte(admin.want(200, "GET", releases, nil, "").raw), &history); err != nil ||
		len(history) != 3 || history[0]["status"] != "current" || history[0]["author"] != "root" {
		t.Fatalf("release history %v %v", history, err)
	}
	if admin.get(clientAPI + "/apps/mobile/config")["version"] != "" {
		t.Fatal("cross-app release")
	}
	rollback := admin.post(releases+"/preview", object{"rollback_id": draft})
	if rollback["release"].(object)["force_update"] != true || rollback["affected_users"] != float64(1) {
		t.Fatal(rollback)
	}
	admin.post(fmt.Sprint(releases, "/", draft, "/rollback"), object{"current_id": second})
	user.want(403, "POST", beat, nil, "")
	if len(admin.list(fmt.Sprint("audit?app_id=", app["id"], "&q=release.rollback"))) != 2 {
		t.Fatal("rollback audit missing")
	}
}

func TestOnlineTimeUnionAndExpiry(t *testing.T) {
	server, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"code": "meter", "name": "计时", "policy": object{"billing_mode": "time", "time_cards": "both", "sessions": 2}})
	id := admin.post(console+"/users", object{"app_id": app["id"], "username": "reader", "password": pass, "features": object{"app.run": 60}})["id"]
	plan := admin.post(console+"/plans", object{"app_id": app["id"], "name": "十小时卡", "price": 800, "kind": "recharge", "online_seconds": 36000})
	_, codes := admin.issue(plan["id"], 1, "")
	admin.post(clientAPI+"/redemptions", object{"app_id": "meter", "username": "reader", "password": pass, "device": "one", "code": codes[0]})
	auth := object{"app_id": "meter", "username": "reader", "device": "one", "password": pass}
	first, second := admin, admin
	devices := admin.pair(clientAPI+"/sessions", auth, object{"app_id": "meter", "username": "reader", "device": "two", "password": pass})
	assertPair(t, devices, 2)
	login := devices[0].value
	first.token = login["token"].(string)
	if login["online_seconds"] != float64(36000) {
		t.Fatal(login)
	}
	until, _ := time.Parse(time.RFC3339, login["valid_until"].(string))
	if time.Until(until) < 150*time.Second {
		t.Fatal("lease did not span calendar boundary")
	}
	second.token = devices[1].value["token"].(string)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := server.db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// Both sessions ran for two hours. Calendar coverage ended one hour ago.
	exec(`UPDATE sessions SET created_at=now()-interval '2 hours';
          UPDATE subjects SET meter_at=now()-interval '2 hours';
          UPDATE grants SET expires_at=now()-interval '1 hour' WHERE feature='app.run'`)
	beat := clientAPI + "/sessions/current/heartbeat"
	if balance := first.post(beat, nil)["online_seconds"].(float64); balance < 32399 || balance > 32400 {
		t.Fatal(balance)
	}
	if balance := second.post(beat, nil)["online_seconds"].(float64); balance < 32399 || balance > 32400 {
		t.Fatal("overlapping time deducted twice", balance)
	}
	first.want(200, "DELETE", clientAPI+"/sessions/current", nil, "")
	second.want(200, "DELETE", clientAPI+"/sessions/current", nil, "")
	detail := fmt.Sprint(console, "/users/", id)
	if currentReport(admin, app["id"].(float64))["online_time"] != float64(1) || len(admin.list("users?status=online_time")) != 1 {
		t.Fatal("usage filter")
	}
	if len(admin.get(detail)["time_history"].([]any)) < 3 {
		t.Fatal("time ledger missing")
	}
	// Reproject the final stopped intervals twice to detect post-logout billing.
	var initial, final int64
	if err := server.db.QueryRow(ctx, "SELECT remaining_us FROM subject_balances").Scan(&initial); err != nil {
		t.Fatal(err)
	}
	admin.get(detail)
	if err := server.db.QueryRow(ctx, "SELECT remaining_us FROM subject_balances").Scan(&final); err != nil || initial != final {
		t.Fatal(initial, final, err)
	}

	// An abandoned 180-second lease is all that can be consumed during downtime.
	exec(`UPDATE subjects SET meter_at=now()-interval '1 hour';
          UPDATE sessions SET created_at=now()-interval '1 hour',valid_until=now()-interval '57 minutes',revoked_at=NULL`)
	restarted, err := New(server.db, base64.StdEncoding.EncodeToString(make([]byte, 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.maintain(ctx); err != nil {
		t.Fatal(err)
	}
	replacement := httptest.NewServer(restarted.Router(nil, nil))
	defer replacement.Close()
	first.base = replacement.URL
	login = first.post(clientAPI+"/sessions", auth)
	first.token = login["token"].(string)
	if balance := login["online_seconds"].(float64); balance < 32219 || balance > 32220 {
		t.Fatal("restart overcharge", balance)
	}
	path := fmt.Sprint(console, "/apps/", app["id"])
	app["status"] = "free"
	admin.want(200, "PUT", path, app, "")
	exec(`UPDATE subjects SET meter_at=now()-interval '5 minutes';
          UPDATE sessions SET created_at=now()-interval '5 minutes' WHERE valid_until>now()`)
	first.post(beat, nil)
	app["status"] = "normal"
	admin.want(200, "PUT", path, app, "")
	if balance := first.post(beat, nil)["online_seconds"].(float64); balance < 32219 {
		t.Fatal("free mode charged", balance)
	}
	// A short balance caps the lease and is consumed exactly once.
	exec("UPDATE subjects SET online_us=3000000,meter_at=clock_timestamp()")
	lease := first.post(beat, nil)
	until, _ = time.Parse(time.RFC3339, lease["valid_until"].(string))
	if time.Until(until) > 3*time.Second {
		t.Fatal("lease exceeded balance")
	}
	exec(`UPDATE sessions SET created_at=now()-interval '5 seconds',valid_until=now()-interval '1 second' WHERE valid_until>now();
          UPDATE subjects SET meter_at=now()-interval '5 seconds'`)
	first.want(403, "POST", clientAPI+"/sessions", auth, "")
	if admin.get(detail)["online_seconds"] != float64(0) {
		t.Fatal("exhaustion not recorded")
	}
	adjustment := object{"action": "online_time", "amount": 120, "reason": "补偿"}
	for range 2 {
		admin.want(200, "POST", detail, adjustment, "manual-credit")
	}
	if got := admin.get(detail)["online_seconds"]; got != float64(120) {
		t.Fatal(got)
	}
	first.token = first.post(clientAPI+"/sessions", auth)["token"].(string)
	admin.account(id.(float64), object{"action": "online_time", "amount": -100})
	session := admin.list("sessions")[0].(object)
	end, err := time.Parse(time.RFC3339, session["valid_until"].(string))
	if err != nil || time.Until(end) > 20*time.Second {
		t.Fatal("manual adjustment did not cap active lease", session)
	}
	admin.want(200, "DELETE", fmt.Sprint(console, "/sessions/", session["id"]), nil, "")
	first.want(401, "POST", beat, nil, "")
	if err := server.db.QueryRow(ctx, "SELECT online_us,remaining_us FROM subjects JOIN subject_balances ON subject_id=id").Scan(&initial, &final); err != nil || initial != final || initial > 20000000 {
		t.Fatal("forced logout did not settle", initial, final, err)
	}
	admin.account(id.(float64), object{"action": "online_time", "amount": -secondsLeft(initial)})
	cleared := admin.get(detail)
	last := cleared["time_history"].([]any)[0].(object)
	if cleared["online_seconds"] != float64(0) || last["amount"] != -float64(initial)/microsPerSecond {
		t.Fatal("last fractional second not cleared", last)
	}
	previous := admin.get(fmt.Sprint(detail, "?time_before=", last["id"]))["time_history"].([]any)[0].(object)
	if previous["id"].(float64) >= last["id"].(float64) {
		t.Fatal("time ledger cursor", previous)
	}
}

func TestPointEntryAndCardSnapshots(t *testing.T) {
	_, admin, pass := setup(t)
	policy := object{"billing_mode": "points", "costs": object{"export": 2, "premium": 3},
		"cost_requires_grant": object{"export": false, "premium": true}, "trial_points": 2}
	app := admin.post(console+"/apps", object{"name": "导出", "code": "export", "policy": policy})
	id := admin.post(console+"/users", object{"app_id": app["id"], "username": "reader", "password": pass})["id"].(float64)
	auth := object{"app_id": "export", "username": "reader", "device": "one", "password": pass}
	user := admin
	user.token = admin.post(clientAPI+"/sessions", auth)["token"].(string)
	charge := clientAPI + "/point-debits"
	if user.get(clientAPI + "/sessions/current/features/app.run")["cost"] != float64(0) {
		t.Fatal("free feature blocked")
	}
	user.want(409, "GET", clientAPI+"/sessions/current/features/export", nil, "")
	user.want(409, "POST", charge, object{"feature": "export"}, "")
	user.post(clientAPI+"/accounts/trial", auth)
	user.want(403, "POST", charge, object{"feature": "premium"}, "")
	for range 2 {
		if left := user.want(200, "POST", charge, object{"feature": "export"}, "feature-export").value["points"]; left != float64(0) {
			t.Fatal(left)
		}
	}
	user.post(clientAPI+"/sessions/current/heartbeat", nil)
	if len(admin.list("users?status=points_only")) != 1 || len(admin.list("users?status=expired")) != 0 {
		t.Fatal("point users marked expired")
	}
	plan := admin.post(console+"/plans", object{"app_id": app["id"], "kind": "single", "name": "点数单卡", "price": 900, "points": 15})
	_, cards := admin.issue(plan["id"], 2, "")
	single := object{"app_id": "export", "card": cards[0], "device": "one"}
	for range 2 {
		if admin.post(clientAPI+"/sessions", single)["points"] != float64(15) {
			t.Fatal("repeated credit")
		}
	}
	path := fmt.Sprint(console, "/apps/", app["id"])
	if p := admin.post(path+"/billing-preview", object{"billing_mode": "mixed", "time_cards": "both"}); p["paused_plans"] != float64(1) || p["unused_cards"] != float64(1) {
		t.Fatal(p)
	}
	admin.account(id, object{"action": "points", "amount": 2})
	app["policy"].(object)["billing_mode"] = "mixed"
	admin.want(200, "PUT", path, app, "")
	user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
	for range 2 {
		if user.want(200, "POST", charge, object{"feature": "export"}, "last-points").value["points"] != float64(0) {
			t.Fatal("legacy point retry")
		}
	}
	admin.account(id, object{"action": "points", "amount": 2})
	admin.want(403, "POST", clientAPI+"/sessions", auth, "")
	admin.account(id, object{"action": "points", "amount": -2})
	single["card"] = cards[1]
	admin.post(clientAPI+"/sessions", single)
	admin.want(403, "POST", console+"/quotes", object{"plan_id": plan["id"], "quantity": 1}, "")
	combo := admin.post(console+"/plans", object{"app_id": app["id"], "kind": "recharge", "name": "组合卡", "price": 3000,
		"features": object{"app.run": 3600}, "online_seconds": 7200, "points": 100})
	_, keys := admin.issue(combo["id"], 1, "")
	combo["online_seconds"] = 120
	admin.want(200, "PUT", fmt.Sprint(console, "/plans/", combo["id"]), combo, "")
	query := object{"app_id": "export", "device": "one", "code": keys[0]}
	if admin.post(clientAPI+"/redemptions/preview", query)["online_seconds"] != float64(7200) {
		t.Fatal("snapshot was changed")
	}
	auth["code"] = keys[0]
	credit := admin.post(clientAPI+"/redemptions", auth)
	if credit["points"] != float64(100) || credit["online_seconds"] != float64(7200) || credit["calendar_expires_at"] == nil {
		t.Fatal(credit)
	}
	delete(auth, "code")
	user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
	if user.post(charge, object{"feature": "export"})["points"] != float64(98) {
		t.Fatal("combo charge")
	}
	for _, resource := range []string{"cards", "batches", "redemptions"} {
		if admin.list(resource)[0].(object)["online_seconds"] != float64(7200) {
			t.Fatal(resource)
		}
	}
}

func TestOnlineGiftsTrialAndUnbind(t *testing.T) {
	_, admin, pass := setup(t)
	policy := object{"billing_mode": "time", "time_cards": "online", "devices": 1, "register": true,
		"gift_online_seconds": 7200, "trial_online_seconds": 600, "unbind_online_seconds": 300}
	app := admin.post(console+"/apps", object{"code": "studio", "name": "工作室", "policy": policy})
	admin.want(400, "POST", console+"/plans", object{"app_id": app["id"], "kind": "single", "price": 100, "name": "自然时间卡", "features": object{"app.run": 3600}}, "")
	auth := object{"app_id": "studio", "username": "gift", "password": pass, "device": "one"}
	gift := admin.post(clientAPI+"/accounts", auth)
	if gift["online_seconds"] != float64(7200) {
		t.Fatal(gift)
	}
	user := admin
	user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
	user.want(409, "POST", clientAPI+"/accounts/trial", auth, "")
	for range 2 {
		user.want(200, "POST", clientAPI+"/accounts/unbind", auth, "unbind-once")
	}
	user.want(401, "POST", clientAPI+"/sessions/current/heartbeat", nil, "")
	path := fmt.Sprint(console, "/users/", gift["id"])
	detail := admin.get(path)
	if left := detail["online_seconds"].(float64); left > 6900 || left < 6898 {
		t.Fatal("unbind fee", left)
	}
	if len(detail["devices"].([]any)) != 0 {
		t.Fatal("bound device after unbind")
	}
	admin.want(409, "POST", path, object{"action": "online_time", "amount": -7200, "reason": "测试余额不足"}, "")
	admin.want(400, "POST", path, object{"action": "online_time", "amount": 5}, "")
	admin.want(400, "POST", path, object{"action": "points", "amount": 10, "reason": "纯时间用户"}, "")
	admin.post(console+"/users", object{"app_id": app["id"], "username": "trial", "password": pass})
	auth["username"] = "trial"
	if user.post(clientAPI+"/accounts/trial", auth)["online_seconds"] != float64(600) {
		t.Fatal("online trial")
	}
	user.want(409, "POST", clientAPI+"/accounts/trial", auth, "")
	if user.post(clientAPI+"/sessions", auth)["online_seconds"] != float64(600) {
		t.Fatal("trial login")
	}
}

func TestOperatorRedemptionAndOldSnapshot(t *testing.T) {
	server, admin, pass := setup(t)
	ctx := context.Background()
	app := admin.post(console+"/apps", object{"code": "print", "name": "印刷", "policy": object{
		"billing_mode": "mixed", "time_cards": "both", "costs": object{"export": 2}, "cost_requires_grant": object{"export": false}}})
	agentID := admin.post(console+"/agents", object{"username": "seller", "password": pass, "apps": []any{app["id"]}, "permissions": agentPermissions, "rate_bp": 8000})["id"]
	admin.post(console+"/funds", object{"agent_id": agentID, "amount": 10000, "reason": "预付"})
	agent := admin.login("seller", pass)
	plan := admin.post(console+"/plans", object{"app_id": app["id"], "name": "月卡", "kind": "recharge", "price": 3000,
		"features": object{"app.run": 2592000}, "points": 100, "online_seconds": 36000})
	batch, cards := agent.issue(plan["id"], 1, "retry-combo")
	if batch["total"] != float64(2400) {
		t.Fatal("agent charge", batch)
	}
	user := admin.post(console+"/users", object{"app_id": app["id"], "username": "reader", "password": pass,
		"features": object{"app.run": 3600}, "points": 10, "online_seconds": 60})
	path := fmt.Sprint(console, "/users/", user["id"])
	before := admin.get(path)
	redemptions := path + "/redemptions"
	input := object{"code": cards[0]}
	agent.want(403, "POST", redemptions, input, "")
	preview := admin.post(redemptions+"/preview", input)
	auth := object{"app_id": "print", "username": "reader", "password": pass, "device": "one", "code": cards[0]}
	clientPreview := admin.post(clientAPI+"/redemptions/preview", auth)
	if preview["online_seconds"] != float64(36000) || preview["remaining_online_seconds"] != float64(36060) ||
		preview["points_after"] != float64(110) || clientPreview["calendar_expires_at"] != preview["calendar_expires_at"] {
		t.Fatal("preview projection", preview, clientPreview)
	}
	if len(admin.list("cards?status=new")) != 1 || admin.get(path)["points"] != before["points"] {
		t.Fatal("preview credited card")
	}
	for range 2 {
		result := admin.want(200, "POST", redemptions, input, "console-recharge").value
		expected, parseErr := time.Parse(time.RFC3339, preview["calendar_expires_at"].(string))
		actual, err := time.Parse(time.RFC3339, result["calendar_expires_at"].(string))
		if result["points"] != preview["points_after"] || result["online_seconds"] != preview["remaining_online_seconds"] ||
			err != nil || parseErr != nil || !actual.Equal(expected) {
			t.Fatal("preview mismatch", result, preview)
		}
	}
	admin.want(409, "POST", clientAPI+"/redemptions", auth, "")
	if admin.get(path)["owner_id"] != agentID {
		t.Fatal("lost service agent")
	}
	reconciled := admin.post(console+"/funds/reconcile", nil)
	if reconciled["balance"] != float64(7600) || len(reconciled["wallet_errors"].([]any))+len(reconciled["batch_errors"].([]any))+len(reconciled["card_errors"].([]any)) != 0 {
		t.Fatal("combo card wallet reconciliation", reconciled)
	}
	plan["online_seconds"] = 0
	plan["points"] = 5
	admin.want(200, "PUT", fmt.Sprint(console, "/plans/", plan["id"]), plan, "")
	old, keys := admin.issue(plan["id"], 1, "")
	// v4 batches did not contain either of the new fields.
	if _, err := server.db.Exec(ctx, "UPDATE batches SET snapshot=snapshot-'online_seconds'-'billing_mode' WHERE id=$1", int64(old["batch_id"].(float64))); err != nil {
		t.Fatal(err)
	}
	app["policy"].(object)["billing_mode"] = "time"
	admin.want(200, "PUT", fmt.Sprint(console, "/apps/", app["id"]), app, "")
	auth["code"] = keys[0]
	if credit := admin.post(clientAPI+"/redemptions", auth); credit["points"] != float64(115) || credit["online_seconds"] != float64(36060) {
		t.Fatal(credit)
	}
	delete(auth, "code")
	client := admin
	client.token = client.post(clientAPI+"/sessions", auth)["token"].(string)
	if client.post(clientAPI+"/point-debits", object{"feature": "export"})["points"] != float64(113) {
		t.Fatal("previously sold points")
	}
	admin.post(console+"/users", object{"app_id": app["id"], "username": "fresh", "password": pass, "features": object{"app.run": 60}})
	auth["username"] = "fresh"
	if len(admin.post(clientAPI+"/sessions", auth)["costs"].(object)) != 0 {
		t.Fatal("legacy rates on new time user")
	}
	job := admin.post(console+"/jobs", object{"action": "export", "resource": "redemptions", "all": true})
	if ok, err := server.runChunk(ctx); err != nil || !ok {
		t.Fatal(err)
	}
	csv := admin.want(200, "GET", fmt.Sprint(console, "/jobs/", job["id"], "/download"), nil, "").raw
	if !strings.Contains(csv, "online_seconds") || !strings.Contains(csv, "36000") || !strings.Contains(csv, "2592000") || strings.Contains(csv, cards[0]) {
		t.Fatal("redemption export missing original benefits or exposing code")
	}
}
