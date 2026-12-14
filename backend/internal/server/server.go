// Package server assembles the HTTP API from the modules.
package server

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/access"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/booking"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/materials"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/property"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/reporting"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// New builds the Gin engine. payments is shared with the worker in tests.
func New(d app.Deps, payments *billing.Payments) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.ContextWithFallback = true
	_ = r.SetTrustedProxies(nil)
	r.Use(httpx.RequestIDMiddleware(), httpx.Recovery(), httpx.Logger(), httpx.SecurityHeaders())
	r.NoRoute(httpx.NoRoute)
	r.NoMethod(httpx.NoMethod)
	r.HandleMethodNotAllowed = true

	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/readyz", readiness(d))

	v1 := r.Group("/api/v1")
	v1.GET("/openapi.yaml", serveSpec)
	v1.GET("/docs", swaggerUI)

	anySession := v1.Group("", d.Auth.Any())
	staff := v1.Group("", d.Auth.Staff())
	platform := v1.Group("/platform", d.Auth.Platform())
	prop := staff.Group("/properties/:propertyId", d.Auth.PropertyScope())

	(&access.Module{Deps: d}).Routes(v1, anySession, staff, platform)
	(&property.Module{Deps: d}).Routes(staff, prop)
	(&booking.Module{Deps: d, Payments: payments}).Routes(v1, prop)
	billingModule := &billing.Module{Deps: d, Payments: payments}
	billingModule.Routes(prop)
	billingModule.PublicRoutes(v1)
	(&materials.Module{Deps: d}).Routes(staff, prop)
	(&reporting.Module{Deps: d}).Routes(prop)
	(&policy.Module{Deps: d}).Routes(prop)
	return r
}

// readiness checks required dependencies. Redis is optional: it is reported but never fails
// readiness, because PostgreSQL remains authoritative and the API degrades without the cache.
func readiness(d app.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		checks := gin.H{}
		status := http.StatusOK
		// The backlog function only exists once migrations have run, so this also checks the schema.
		var pending, dead int64
		var oldest *time.Time
		err := d.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT pending, dead, oldest_pending FROM app_outbox_backlog()`).Scan(&pending, &dead, &oldest)
		})
		if err != nil {
			checks["postgres"], status = "unavailable", http.StatusServiceUnavailable
		} else {
			checks["postgres"] = "ok"
			checks["outbox"] = gin.H{"pending": pending, "dead": dead, "oldestPendingAt": oldest}
		}
		switch {
		case !d.Cache.Enabled():
			checks["redis"] = "disabled"
		case d.Cache.Ping(ctx) != nil:
			checks["redis"] = "degraded"
		default:
			checks["redis"] = "ok"
		}
		c.JSON(status, gin.H{"status": map[bool]string{true: "ready", false: "not_ready"}[status == http.StatusOK], "checks": checks})
	}
}

// SpecPath locates api/openapi.yaml (OPENAPI_PATH overrides).
func SpecPath() string {
	if p := os.Getenv("OPENAPI_PATH"); p != "" {
		return p
	}
	for _, p := range []string{"api/openapi.yaml", "../api/openapi.yaml", "../../api/openapi.yaml", "/app/api/openapi.yaml"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "api/openapi.yaml"
}

func serveSpec(c *gin.Context) {
	b, err := os.ReadFile(SpecPath())
	if err != nil {
		httpx.Fail(c, httpx.NotFound("OpenAPI document"))
		return
	}
	c.Data(http.StatusOK, "application/yaml", b)
}

const swaggerHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Hotel SaaS API</title>
<link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css"></head>
<body><div id="ui"></div><script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>SwaggerUIBundle({url: "/api/v1/openapi.yaml", dom_id: "#ui"});</script></body></html>`

func swaggerUI(c *gin.Context) {
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(swaggerHTML))
}
