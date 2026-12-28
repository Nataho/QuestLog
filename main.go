package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	port := envOr("PORT", "8080")
	dbPath := envOr("DB_PATH", "./data/questlog.db")
	publicURL := strings.TrimSpace(os.Getenv("PUBLIC_URL"))
	baseURL := strings.TrimSpace(os.Getenv("BASE_URL"))
	createInviteFlag := flag.Bool("create-invite", false, "create a Guild Invite code, print it, and exit")
	inviteUses := flag.Int("invite-uses", 1, "max uses for -create-invite")
	inviteDays := flag.Int("invite-days", 7, "days until the created invite expires (0 = never)")
	backupPath := flag.String("backup", "", "write a consistent SQLite snapshot with VACUUM INTO to this path and exit")
	flag.Parse()

	createInvite := *createInviteFlag || envTruthy(os.Getenv("CREATE_INVITE"))
	secureCookies := parseOptionalBool(os.Getenv("SECURE_COOKIES"))
	memKB := parseUint32Env("ARGON2_MEMORY_KB")
	iters := parseUint32Env("ARGON2_ITERATIONS")

	db, err := openDB(dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "questlog: open database:", err)
		os.Exit(1)
	}
	defer db.Close()

	if *backupPath != "" {
		if err := vacuumInto(db.write, *backupPath); err != nil {
			fmt.Fprintln(os.Stderr, "questlog: backup:", err)
			os.Exit(1)
		}
		fmt.Printf("Backup written: %s\n", *backupPath)
		return
	}

	if createInvite {
		code, err := createInviteCode(db, nil, *inviteUses, *inviteDays)
		if err != nil {
			fmt.Fprintln(os.Stderr, "questlog: create invite:", err)
			os.Exit(1)
		}
		fmt.Printf("Guild Invite code: %s\n", code)
		return
	}

	app, err := newApp(db, Config{
		PublicURL:     publicURL,
		BaseURL:       baseURL,
		SecureCookies: secureCookies,
		ArgonMemoryKB: memKB,
		ArgonIters:    iters,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "questlog:", err)
		os.Exit(1)
	}

	// Hourly expired-session cleanup and 5-minute recurring-quest occurrence ticker.
	stopCleanup := make(chan struct{})
	if err := ensureAllRecurringOccurrences(db, app.now()); err != nil {
		app.logger.Printf("recurring occurrences: %v", err)
	}
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := app.store.deleteExpired(time.Now()); err != nil {
					app.logger.Printf("session cleanup: %v", err)
				}
			case <-stopCleanup:
				return
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := ensureAllRecurringOccurrences(db, app.now()); err != nil {
					app.logger.Printf("recurring occurrences: %v", err)
				}
			case <-stopCleanup:
				return
			}
		}
	}()

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		app.logger.Printf("listening on :%s (db %s)", port, dbPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		fmt.Fprintln(os.Stderr, "questlog: server:", err)
		os.Exit(1)
	case <-ctx.Done():
	}
	close(stopCleanup)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func createInviteCode(db *DB, createdBy *int64, uses, days int) (string, error) {
	if uses < 1 || uses > 100 {
		return "", fmt.Errorf("invite uses must be between 1 and 100")
	}
	if days < 0 || days > 365 {
		return "", fmt.Errorf("invite days must be between 0 and 365")
	}
	code, err := generateInviteCode()
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	var expires *string
	if days > 0 {
		v := utcStamp(now.Add(time.Duration(days) * 24 * time.Hour))
		expires = &v
	}
	if err := createInvite(db, code, createdBy, uses, expires, utcStamp(now)); err != nil {
		return "", err
	}
	return code, nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envTruthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func parseOptionalBool(s string) *bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		v := true
		return &v
	case "0", "false", "no", "off":
		v := false
		return &v
	}
	return nil
}

func parseUint32Env(key string) uint32 {
	v, err := strconv.ParseUint(strings.TrimSpace(os.Getenv(key)), 10, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}
