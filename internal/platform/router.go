package platform

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *Server) Router(static fs.FS, spec []byte) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ any) {
		c.AbortWithStatusJSON(500, gin.H{"code": "INTERNAL", "message": "服务出现异常"})
	}))
	router.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "same-origin")
		c.Header("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; font-src 'self' data:")
		c.Next()
	})
	router.GET("/health", func(c *gin.Context) {
		if err := s.db.Ping(c.Request.Context()); err != nil {
			c.Status(503)
			return
		}
		c.JSON(200, gin.H{"status": "ok"})
	})
	router.GET("/openapi.yaml", func(c *gin.Context) { c.Data(200, "application/yaml; charset=utf-8", spec) })

	client := router.Group("/api/client/v1")
	client.GET("/apps/:app_id/config", s.endpoint("", config))
	client.POST("/accounts", s.endpoint("", register))
	client.POST("/accounts/trial", s.endpoint("", trial))
	client.POST("/accounts/unbind", s.endpoint("", unbind))
	client.POST("/accounts/password", s.endpoint("", accountPassword))
	client.POST("/sessions", s.endpoint("", clientLogin))
	client.POST("/sessions/current/heartbeat", s.endpoint("", heartbeat))
	client.DELETE("/sessions/current", s.endpoint("", clientLogout))
	client.GET("/sessions/current/features/:code", s.endpoint("", checkFeature))
	client.GET("/sessions/current/data", s.endpoint("", clientData))
	client.PUT("/sessions/current/data", s.endpoint("", clientData))
	client.POST("/redemptions/preview", s.endpoint("", previewRedemption))
	client.POST("/redemptions", s.endpoint("", redeem))
	client.POST("/point-debits", s.endpoint("", pointDebit))

	api := router.Group("/api/console/v1")
	api.POST("/login", s.endpoint("", consoleLogin))
	api.GET("/me", s.endpoint("login", me))
	api.POST("/logout", s.endpoint("login", consoleLogout))
	api.POST("/password", s.endpoint("login", consolePassword))
	api.GET("/lists/:resource", s.endpoint("login", listing))
	api.POST("/apps", s.endpoint("admin", saveApp))
	api.PUT("/apps/:id", s.endpoint("admin", saveApp))
	api.POST("/apps/:id/billing-preview", s.endpoint("admin", previewBilling))
	releases := api.Group("/apps/:id/releases")
	releases.GET("", s.endpoint("admin", releaseHistory))
	releases.POST("", s.endpoint("admin", saveDraft))
	releases.PUT("/:release_id", s.endpoint("admin", saveDraft))
	releases.POST("/preview", s.endpoint("admin", previewRelease))
	releases.POST("/publish", s.endpoint("admin", publishRelease))
	releases.POST("/:release_id/rollback", s.endpoint("admin", publishRelease))
	api.POST("/plans", s.endpoint("admin", savePlan))
	api.PUT("/plans/:id", s.endpoint("admin", savePlan))
	api.POST("/users", s.endpoint("admin", createUser))
	api.GET("/users/:id", s.endpoint("users", userDetail))
	api.POST("/users/:id", s.endpoint("users", changeUser))
	api.POST("/users/:id/redemptions/preview", s.endpoint("admin", consoleRedemption(true)))
	api.POST("/users/:id/redemptions", s.endpoint("admin", consoleRedemption(false)))
	api.DELETE("/sessions/:id", s.endpoint("users", kick))
	api.POST("/denylist", s.endpoint("admin", denyAdd))
	api.DELETE("/denylist/:id", s.endpoint("admin", denyRemove))
	api.POST("/agents", s.endpoint("agents", saveAgent))
	api.PUT("/agents/:id", s.endpoint("admin", saveAgent))
	api.GET("/agents/tree", s.endpoint("agents", agentTree))
	api.PUT("/agent-bulletin", s.endpoint("admin", saveBulletin))
	api.POST("/funds", s.endpoint("funds", fundAgent))
	api.POST("/funds/reverse", s.endpoint("admin", reverseTransfer))
	api.POST("/funds/redeem", s.endpoint("login", walletRedeem))
	api.POST("/funds/reconcile", s.endpoint("admin", runCheck))
	api.POST("/quotes", s.endpoint("issue", quoteCards))
	api.POST("/batches", s.endpoint("issue", issueCards))
	api.POST("/batches/:id/reverse", s.endpoint("admin", reverseOrder))
	api.GET("/batches/:id/download", s.endpoint("issue", downloadBatch))
	api.POST("/cards/search", s.endpoint("card_access", searchCards))
	api.POST("/cards/:id/copy", s.endpoint("issue", copyCard))
	api.POST("/cards/copy", s.endpoint("issue", copyCards))
	api.POST("/cards/preview", s.endpoint("card_access", previewCards))
	for _, action := range []string{"freeze", "unfreeze", "void", "delete"} {
		api.POST("/cards/:id/"+action, s.endpoint("card_access", changeCard(action)))
	}
	api.GET("/reports", s.endpoint("reports", report))
	api.POST("/jobs", s.endpoint("login", createJob))
	api.GET("/jobs/:id/failures", s.endpoint("login", jobFailures))
	api.POST("/jobs/:id/retry", s.endpoint("login", retryJob))
	api.GET("/jobs/:id/download", s.endpoint("login", jobDownload))

	router.NoRoute(func(c *gin.Context) {
		name := strings.TrimPrefix(c.Request.URL.Path, "/")
		if c.Request.Method != "GET" || strings.HasPrefix(name, "api/") || static == nil {
			c.JSON(404, missing)
			return
		}
		if path.Ext(name) == "" {
			name = "index.html"
		}
		if !fs.ValidPath(name) {
			c.Status(404)
			return
		}
		if name == "index.html" {
			c.Header("Cache-Control", "no-cache")
			body, err := fs.ReadFile(static, name)
			if err != nil {
				c.Status(404)
				return
			}
			c.Data(200, "text/html; charset=utf-8", body)
			return
		}
		c.FileFromFS(name, http.FS(static))
	})
	return router
}
