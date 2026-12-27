package platform

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAppPolicyAndSessionLifecycle(t *testing.T) {
	server, admin, password := setup(t)
	app := admin.post(console+"/apps", object{"name": "在线校验", "code": "demo", "policy": object{"register": true, "reg_limit": 1, "replace": false}})
	appID := app["id"].(float64)
	user := object{"username": "reader", "app_id": "demo", "password": password, "version": "1.0.0", "device": "reader-desktop"}
	account := admin.post(clientAPI+"/accounts", user)
	id := account["id"].(float64)
	user["username"] = "other"
	admin.want(403, "POST", clientAPI+"/accounts", user, "")
	user["username"] = "reader"
	admin.want(403, "POST", clientAPI+"/sessions", user, "")
	path := fmt.Sprint(console, "/apps/", appID)
	app["status"] = "free"
	admin.want(200, "PUT", path, app, "")
	c := admin
	c.token = c.post(clientAPI+"/sessions", user)["token"].(string)
	c.want(409, "POST", clientAPI+"/sessions", user, "")
	rule := admin.post(console+"/denylist", object{"app_id": appID, "kind": "ip", "value": "127.0.0.1", "reason": "验证停用"})
	admin.want(403, "POST", clientAPI+"/sessions", user, "")
	admin.want(200, "DELETE", fmt.Sprint(console, "/denylist/", rule["id"]), nil, "")
	c.token = c.post(clientAPI+"/sessions", user)["token"].(string)
	app["status"] = "stopped"
	admin.want(200, "PUT", path, app, "")
	c.want(401, "POST", clientAPI+"/sessions/current/heartbeat", nil, "")
	c.want(403, "POST", clientAPI+"/sessions", user, "")
	app["status"] = "normal"
	admin.want(200, "PUT", path, app, "")
	admin.account(id, object{"action": "grant", "feature": "app.run", "expires_at": time.Now().Add(time.Hour)})
	c.token = c.post(clientAPI+"/sessions", user)["token"].(string)
	newPassword := randomCode(9)
	user["new_password"] = newPassword
	c.post(clientAPI+"/accounts/password", user)
	delete(user, "new_password")
	c.want(401, "POST", clientAPI+"/sessions/current/heartbeat", nil, "")
	c.want(401, "POST", clientAPI+"/sessions", user, "")
	user["password"] = newPassword
	c.token = c.post(clientAPI+"/sessions", user)["token"].(string)
	c.want(200, "DELETE", clientAPI+"/sessions/current", nil, "")
	c.want(401, "POST", clientAPI+"/sessions/current/heartbeat", nil, "")
	admin.account(id, object{"action": "grant", "feature": "app.run", "expires_at": time.Now().Add(45 * time.Second)})
	login := c.post(clientAPI+"/sessions", user)
	end, _ := time.Parse(time.RFC3339, login["valid_until"].(string))
	if time.Until(end) > 45*time.Second {
		t.Fatal("lease exceeds grant")
	}
	c.token = login["token"].(string)
	if _, err := server.db.Exec(context.Background(), "UPDATE sessions SET valid_until=clock_timestamp() WHERE revoked_at IS NULL"); err != nil {
		t.Fatal(err)
	}
	c.want(401, "POST", clientAPI+"/sessions/current/heartbeat", nil, "")
	if _, err := server.db.Exec(context.Background(), "UPDATE grants SET expires_at=clock_timestamp()"); err != nil {
		t.Fatal(err)
	}
	c.want(403, "POST", clientAPI+"/sessions", user, "")
	if len(admin.list("users?status=expired")) != 1 || len(admin.list("users?status=long_term")) != 0 {
		t.Fatal("expiry filter")
	}
	admin.post(console+"/password", object{"old": password, "password": newPassword})
	admin.want(401, "GET", console+"/me", nil, "")
	admin.login("root", newPassword)
}

func TestTightenLiveSessionLimits(t *testing.T) {
	_, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"name": "客户端", "code": "d", "policy": object{"sessions": 3}})
	admin.post(console+"/users", object{"username": "reader", "app_id": app["id"], "password": pass, "features": object{"app.run": 3600}})
	auth := object{"username": "reader", "password": pass, "app_id": "d", "version": "1.0.0"}
	login := func(device string) testUser {
		t.Helper()
		auth["device"] = device
		user := admin
		user.token = user.post(clientAPI+"/sessions", auth)["token"].(string)
		return user
	}
	update := func(devices, sessions int, replace bool) {
		t.Helper()
		p := app["policy"].(object)
		p["devices"], p["sessions"], p["replace"] = devices, sessions, replace
		admin.want(200, "PUT", fmt.Sprint(console, "/apps/", app["id"]), app, "")
	}
	beat := clientAPI + "/sessions/current/heartbeat"
	unbound := login("PC-0")
	update(2, 3, true)
	unbound.want(401, "POST", beat, nil, "")
	first := login("PC-1")
	second := login("PC-2")
	update(1, 3, true)
	first.post(beat, nil)
	second.want(401, "POST", beat, nil, "")
	admin.want(403, "POST", clientAPI+"/sessions", auth, "")
	update(2, 3, true)
	second = login("PC-2")
	update(2, 1, true)
	first.want(401, "POST", beat, nil, "")
	second.post(beat, nil)
	update(2, 2, false)
	last := login("PC-1")
	update(2, 1, false)
	last.want(401, "POST", beat, nil, "")
	second.post(beat, nil)
}

func TestCommercialTerms(t *testing.T) {
	server, admin, pass := setup(t)
	app := admin.post(console+"/apps", object{"code": "shop", "name": "商城"})["id"]
	plan := admin.post(console+"/plans", object{"app_id": app, "kind": "recharge", "features": object{"app.run": 86400}, "name": "日卡", "price": 1000})
	parentInput := object{"username": "manager", "password": pass, "apps": []any{app}, "permissions": agentPermissions, "rate_bp": 6000,
		"scope": "tree", "transfer_bp": 8000, "opening_fee": 100, "opening_bonus": 20, "child_rate_bp": 9000}
	managerID := admin.post(console+"/agents", parentInput)["id"]
	manager := admin.login("manager", pass)
	bulletin := console + "/agent-bulletin"
	manager.want(403, "PUT", bulletin, object{"body": "管理端操作"}, "")
	admin.want(200, "PUT", bulletin, object{"body": "渠道运营通知"}, "")
	if manager.get(console + "/me")["bulletin"] != "渠道运营通知" {
		t.Fatal("missing agent bulletin")
	}
	admin.want(200, "PUT", bulletin, object{"body": ""}, "")
	if manager.get(console + "/me")["bulletin"] != "" {
		t.Fatal("bulletin still visible")
	}
	childInput := object{"username": "agent", "password": pass, "parent_id": managerID, "apps": []any{app}, "permissions": []string{"users", "issue", "reports"}, "rate_bp": 9000, "expected_fee": 100}
	manager.want(409, "POST", console+"/agents", childInput, "open-agent")
	if len(manager.list("agents")) != 0 {
		t.Fatal("failed order created account")
	}
	admin.post(console+"/funds", object{"agent_id": managerID, "amount": 10000, "reason": "预付"})
	childID := manager.want(200, "POST", console+"/agents", childInput, "open-agent").value["id"]
	manager.want(200, "POST", console+"/agents", childInput, "open-agent")
	child := admin.login("agent", pass)
	balance := func(u testUser) float64 { return u.get(console + "/me")["actor"].(object)["balance"].(float64) }
	if balance(manager) != 9900 || balance(child) != 20 {
		t.Fatal("opening terms")
	}
	pay := object{"agent_id": childID, "amount": 5000, "expected_cost": 4000, "reason": "划拨"}
	ref := manager.post(console+"/funds", pay)["ref"]
	if balance(manager) != 5900 || balance(child) != 5020 {
		t.Fatal("discounted transfer")
	}
	admin.post(console+"/funds/reverse", object{"ref": ref, "reason": "冲正"})
	if balance(manager) != 9900 || balance(child) != 20 {
		t.Fatal("discount reversal")
	}
	manager.post(console+"/funds", pay)
	price := object{"plan_id": plan["id"], "price": 750}
	childInput["prices"] = []any{price}
	childInput["password"] = ""
	childPath := fmt.Sprint(console, "/agents/", childID)
	admin.want(200, "PUT", childPath, childInput, "")
	body := object{"plan_id": plan["id"], "quantity": 1}
	quote := child.post(console+"/quotes", body)
	if quote["total"] != float64(750) {
		t.Fatal("override ignored")
	}
	body["version"] = quote["version"]
	price["price"] = 790
	admin.want(200, "PUT", childPath, childInput, "")
	child.want(409, "POST", console+"/batches", body, "outdated-quote")
	if balance(child) != 5020 {
		t.Fatal("stale quote charged")
	}
	order, keys := child.issue(plan["id"], 1, "")
	plan["features"] = object{"app.run": 300}
	admin.want(200, "PUT", fmt.Sprint(console, "/plans/", plan["id"]), plan, "")
	query := object{"app_id": "shop", "device": "pc", "version": "1.0.0", "code": keys[0]}
	preview := clientAPI + "/redemptions/preview"
	card := admin.post(preview, query)
	if card["status"] != "new" || card["features"].(object)["app.run"] != float64(86400) || card["price"] != nil {
		t.Fatal("card preview must show the original benefits and hide pricing")
	}
	uid := admin.post(console+"/users", object{"app_id": app, "username": "buyer", "password": pass})["id"].(float64)
	result := admin.post(clientAPI+"/redemptions", object{"app_id": "shop", "device": "pc", "username": "buyer", "password": pass, "code": keys[0]})
	expiry, err := time.Parse(time.RFC3339, result["features"].(object)["app.run"].(string))
	if err != nil || time.Until(expiry) < 23*time.Hour {
		t.Fatal("snapshot changed after editing plan")
	}
	if card = admin.post(preview, query); card["status"] != "used" || card["username"] != nil {
		t.Fatal("used card preview")
	}
	child.want(403, "POST", fmt.Sprint(console, "/users/", uid), object{"action": "freeze", "reason": "无冻结权限"}, "")
	if len(manager.list("users")) != 1 {
		t.Fatal("subtree visibility")
	}
	admin.account(uid, object{"action": "transfer", "agent_id": managerID})
	if len(child.list("users")) != 0 {
		t.Fatal("transferred user still visible")
	}
	managerPath := fmt.Sprint(console, "/agents/", managerID)
	parentInput["password"] = ""
	parentInput["apps"] = []any{}
	admin.want(200, "PUT", managerPath, parentInput, "")
	admin.want(400, "POST", fmt.Sprint(console, "/users/", uid), object{"action": "transfer", "agent_id": childID, "reason": "上级已取消授权"}, "")
	parentInput["apps"] = []any{app}
	admin.want(200, "PUT", managerPath, parentInput, "")
	if _, err = server.db.Exec(context.Background(), "UPDATE batches SET download_until=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if err = server.maintain(context.Background()); err != nil {
		t.Fatal(err)
	}
	child.want(400, "GET", fmt.Sprint(console, "/batches/", order["batch_id"], "/download"), nil, "")
	price["disabled"] = true
	admin.want(200, "PUT", childPath, childInput, "")
	child.want(403, "POST", console+"/quotes", body, "")
	if len(child.list("plans")) != 0 {
		t.Fatal("disabled plan still visible")
	}
	childInput["disabled"] = true
	admin.want(200, "PUT", childPath, childInput, "")
	child.want(401, "GET", console+"/me", nil, "")
	for _, row := range admin.list("audit?size=200") {
		if strings.Contains(fmt.Sprint(row), pass) || strings.Contains(fmt.Sprint(row), keys[0]) {
			t.Fatal("sensitive data in audit")
		}
	}
}

func TestSharedQuota(t *testing.T) {
	uri := os.Getenv("IKEY_TEST_REDIS_URL")
	if uri == "" {
		t.Skip("set IKEY_TEST_REDIS_URL for shared quota integration")
	}
	key := randomCode(16)
	for i := range 2 {
		s := &Server{}
		closeRedis, err := s.ConfigureRedis(uri)
		if err != nil {
			t.Fatal(err)
		}
		r := &request{Context: context.Background(), Server: s}
		for range 30 {
			if !r.allow(key) {
				t.Fatal("premature limit")
			}
		}
		if i == 1 && r.allow(key) {
			t.Fatal("shared quota not enforced")
		}
		closeRedis()
	}
}
