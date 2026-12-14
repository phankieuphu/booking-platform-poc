// Command migrate applies or reverts SQL migrations using the migration role.
//
//	migrate up            apply all pending migrations
//	migrate down [n]      revert the last n migrations (default 1)
//	migrate status        list applied and pending migrations
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/config"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/logging"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/migrate"
	"github.com/rontech/booking-platform-poc/backend/migrations"
)

func main() {
	cfg := config.Load()
	logging.Setup(cfg.LogLevel, "migrate")
	cmd := "up"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if err := run(context.Background(), cfg.MigrationURL, cmd, os.Args[2:]); err != nil {
		slog.Error("migration failed", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, url, cmd string, args []string) error {
	migs, err := migrate.Load(migrations.FS)
	if err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	r := &migrate.Runner{Conn: conn, Migrations: migs, Log: func(f string, a ...any) { slog.Info(fmt.Sprintf(f, a...)) }}
	switch cmd {
	case "up":
		n, err := r.Up(ctx)
		slog.Info("migrations applied", "count", n)
		return err
	case "down":
		steps := 1
		if len(args) > 0 {
			if steps, err = strconv.Atoi(args[0]); err != nil || steps < 1 {
				return fmt.Errorf("invalid step count %q", args[0])
			}
		}
		n, err := r.Down(ctx, steps)
		slog.Info("migrations reverted", "count", n)
		return err
	case "status":
		applied, err := r.Applied(ctx)
		if err != nil {
			return err
		}
		for _, m := range migs {
			state := "pending"
			if applied[m.Version] {
				state = "applied"
			}
			fmt.Printf("%04d_%-20s %s\n", m.Version, m.Name, state)
		}
		return nil
	}
	return fmt.Errorf("unknown command %q (use up, down, status)", cmd)
}
