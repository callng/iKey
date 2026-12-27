package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLoginMethodFromConfiguration(t *testing.T) {
	for _, tc := range []struct{ mode, username, prompt string }{
		{"card", "", "登录卡密"},
		{"card", "demo", ""},
		{"account", "", ""},
		{"account", "demo", "账号密码"},
		{"both", "", "登录卡密"},
		{"both", "demo", "账号密码"},
	} {
		t.Run(tc.mode+"/"+tc.username, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/apps/studio/config":
					json.NewEncoder(w).Encode(map[string]string{"login_mode": tc.mode})
				case "/sessions":
					var input map[string]string
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
						t.Error(err)
					}
					if tc.username == "" {
						if input["card"] != "test-card" || len(input) != 4 {
							t.Error("expected only app_id, version, device and card")
						}
					} else if input["username"] != tc.username || input["password"] != "test-password" || len(input) != 5 {
						t.Error("expected account credentials only")
					}
					now := time.Now().UTC()
					end := now.Add(time.Minute)
					json.NewEncoder(w).Encode(lease{Token: "test", ServerTime: now, Until: end, Heartbeat: 5, Features: map[string]time.Time{"app.run": end}})
				default:
					json.NewEncoder(w).Encode(map[string]bool{"ok": true})
				}
			}))
			defer server.Close()
			identity := map[string]string{"app_id": "studio", "device": "PC", "version": "1.0"}
			if tc.username != "" {
				identity["username"] = tc.username
			}
			var asked string
			c := &connection{url: server.URL, http: server.Client(), readSecret: func(prompt string) (string, error) {
				asked = prompt
				if prompt == "登录卡密" {
					return "test-card", nil
				}
				return "test-password", nil
			}}
			err := c.run(context.Background(), identity, "app.run", true)
			if asked != tc.prompt || (err == nil) != (tc.prompt != "") {
				t.Fatalf("unexpected prompt or login result: %q %v", asked, err)
			}
		})
	}
}

func TestStartupAndOfflineLease(t *testing.T) {
	for _, mode := range []string{"offline", "revoked", "feature-expired"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/sessions":
					now := time.Now().UTC()
					until := now.Add(1400 * time.Millisecond)
					expiry := until
					if mode == "feature-expired" {
						expiry = now.Add(250 * time.Millisecond)
					}
					json.NewEncoder(w).Encode(lease{Token: "test", ServerTime: now, Until: until, Heartbeat: 1, Features: map[string]time.Time{"app.run": until, "export": expiry}})
				case "/sessions/current/heartbeat":
					if mode == "revoked" {
						w.WriteHeader(401)
						json.NewEncoder(w).Encode(rejection{Code: "SESSION_REVOKED"})
						return
					}
					w.WriteHeader(503)
				default:
					json.NewEncoder(w).Encode(map[string]bool{"ok": true})
				}
			}))
			c := &connection{url: server.URL, http: server.Client()}
			start := time.Now()
			err := c.run(context.Background(), map[string]string{"app_id": "app"}, "export", false)
			elapsed := time.Since(start)
			if err == nil || elapsed > 2*time.Second {
				t.Fatalf("failed to stop: %v %v", err, elapsed)
			}
			if mode == "revoked" && !strings.Contains(err.Error(), "SESSION_REVOKED") {
				t.Fatal("revocation delayed")
			}
			if mode == "feature-expired" && elapsed >= time.Second {
				t.Fatal("feature deadline not applied")
			}
			if mode == "offline" && elapsed < 1300*time.Millisecond {
				t.Fatal("did not retry during permitted time")
			}
			server.Close()
			if err := c.run(context.Background(), map[string]string{"app_id": "app"}, "export", true); err == nil {
				t.Fatal("offline startup succeeded")
			}
		})
	}
}
