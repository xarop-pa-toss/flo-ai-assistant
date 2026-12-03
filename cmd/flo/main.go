package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "run HTTP healthcheck against FLO_ADDR and exit")
	flag.Parse()

	if *healthcheck {
		addr := strings.TrimSpace(os.Getenv("FLO_ADDR"))
		if addr == "" {
			addr = config.DefaultAddr
		}
		if err := runHealthcheck(addr); err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	db, err := store.Open(context.Background(), cfg.DBPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database error: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = db.Close() }()
	repo := store.New(db)

	userCount, err := repo.CountUsers(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "database error: %v\n", err)
		os.Exit(1)
	}
	if userCount == 0 && cfg.BootstrapOwnerPIN == "" && cfg.BootstrapWifePIN == "" {
		log.Printf("no users exist; set FLO_BOOTSTRAP_OWNER_PIN (and optionally FLO_BOOTSTRAP_WIFE_PIN) and restart to create the first household users")
	}
	if _, err := store.BootstrapUsers(context.Background(), repo, bootstrapUsers(cfg)); err != nil {
		fmt.Fprintf(os.Stderr, "bootstrap error: %v\n", err)
		os.Exit(1)
	}

	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{Store: repo})
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Printf("flo listening on %s (%s)", cfg.Addr, cfg.String())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(os.Stderr, "shutdown error: %v\n", err)
			os.Exit(1)
		}
	}
}

func healthcheckURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return "", fmt.Errorf("invalid FLO_ADDR %q: %w", addr, err)
	}
	if port == "" {
		return "", fmt.Errorf("invalid FLO_ADDR %q: missing port", addr)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func runHealthcheck(addr string) error {
	targetURL, err := healthcheckURL(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(targetURL)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}

func bootstrapUsers(cfg config.Config) []store.BootstrapUser {
	users := make([]store.BootstrapUser, 0, 2)
	if cfg.BootstrapOwnerPIN != "" {
		users = append(users, store.BootstrapUser{
			ID:          "u_owner",
			DisplayName: cfg.BootstrapOwnerName,
			Role:        auth.RoleOwner,
			PIN:         cfg.BootstrapOwnerPIN,
		})
	}
	if cfg.BootstrapWifePIN != "" {
		users = append(users, store.BootstrapUser{
			ID:          "u_wife",
			DisplayName: cfg.BootstrapWifeName,
			Role:        auth.RoleWife,
			PIN:         cfg.BootstrapWifePIN,
		})
	}
	return users
}
