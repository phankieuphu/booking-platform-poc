// Package app holds the dependencies shared by every module's services and HTTP handlers.
package app

import (
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/cache"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/clock"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/config"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
)

// Deps is passed to every module.
type Deps struct {
	DB    *db.DB
	Auth  *auth.Authenticator
	Clock clock.Clock
	Cache *cache.Cache
	Cfg   config.Config
}
