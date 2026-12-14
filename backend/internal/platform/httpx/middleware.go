package httpx

import (
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

const requestIDKey = "requestId"

var requestIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

// RequestIDMiddleware accepts a well-formed inbound X-Request-ID or generates one, and echoes it back.
func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-ID")
		if !requestIDRe.MatchString(id) {
			id = ids.New().String()
		}
		c.Set(requestIDKey, id)
		c.Header("X-Request-ID", id)
		c.Next()
	}
}

// RequestID returns the current request ID.
func RequestID(c *gin.Context) string { return c.GetString(requestIDKey) }

// Logger emits one structured log line per request.
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		status := c.Writer.Status()
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		} else if status >= 400 {
			level = slog.LevelWarn
		}
		slog.Log(c.Request.Context(), level, "http_request",
			"requestId", RequestID(c), "method", c.Request.Method, "route", c.FullPath(),
			"status", status, "durationMs", time.Since(start).Milliseconds(), "bytes", c.Writer.Size())
	}
}

// Recovery converts panics into a logged 500 problem response.
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("panic", "requestId", RequestID(c), "panic", r)
				Fail(c, NewError(http.StatusInternalServerError, CodeInternal, "an unexpected error occurred"))
			}
		}()
		c.Next()
	}
}

// SecurityHeaders sets conservative defaults for API responses.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		c.Next()
	}
}

// NoRoute renders unknown routes as problem+json.
func NoRoute(c *gin.Context) { Fail(c, NotFound("route")) }

// NoMethod renders unsupported methods as problem+json.
func NoMethod(c *gin.Context) {
	Fail(c, NewError(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed"))
}
