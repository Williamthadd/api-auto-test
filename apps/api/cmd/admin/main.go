// Command admin performs operator tasks.
//
//	admin gen-key        print a new random APP_ENCRYPTION_KEY (base64, 32 bytes)
//	admin key-status     count secrets per encryption key version
//	admin rotate-keys    re-encrypt all secrets, datasets and AI connections with the current key
//
// Key rotation procedure (docs/security.md):
//  1. Move the current key to APP_ENCRYPTION_PREVIOUS_KEYS as "N:<key>".
//  2. Set APP_ENCRYPTION_KEY to a new key and APP_ENCRYPTION_KEY_VERSION to N+1.
//  3. Restart the API and workers, then run `admin rotate-keys`.
//  4. When `admin key-status` shows only version N+1, remove the old key.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
	"github.com/williamthadd/api-auto-test/apps/api/internal/database"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

const usage = "usage: admin <gen-key | key-status | rotate-keys>"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "admin:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New(usage)
	}
	switch args[0] {
	case "gen-key":
		k, err := secrets.GenerateKey()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, k)
		return err
	case "key-status", "rotate-keys":
	default:
		return errors.New(usage)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := database.Open(cfg.MySQLDSN)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	svc := service.New(repository.NewStore(db), cfg.Keyring, cfg.Limits, slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if args[0] == "rotate-keys" {
		rep, err := svc.RotateKeys(ctx, 200)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "re-encrypted %d secret(s), %d dataset(s) and %d AI connection(s) with key version %d\n", rep.Secrets, rep.Datasets, rep.AIConnections, cfg.Keyring.CurrentVersion()); err != nil {
			return err
		}
	}
	counts, err := svc.KeyVersionCounts(ctx)
	if err != nil {
		return err
	}
	versions := make([]uint16, 0, len(counts))
	for v := range counts {
		versions = append(versions, v)
	}
	slices.Sort(versions)
	if _, err := fmt.Fprintf(out, "current key version: %d\n", cfg.Keyring.CurrentVersion()); err != nil {
		return err
	}
	for _, v := range versions {
		if _, err := fmt.Fprintf(out, "  version %d: %d secret(s)\n", v, counts[v]); err != nil {
			return err
		}
	}
	return nil
}
