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
