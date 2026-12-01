package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/httpapi"
	"github.com/SydneyOwl/release-dispatcher/internal/scriptcheck"
	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == scriptcheck.WorkerArg {
		if err := scriptcheck.ServeWorker(os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 {
		commands := map[string]func() error{"reset-admin": resetAdmin, "gc-artifacts": collectArtifacts, "backup": backup}
		if command, ok := commands[os.Args[1]]; ok {
			if err := command(); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	if len(os.Args) != 1 {
		log.Fatal("usage: release-dispatcher [reset-admin | gc-artifacts | backup]")
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	origin, err := parseOrigin(setting("UPDATE_ORIGIN", "http://localhost:8080"))
	if err != nil {
		return err
	}
	var trustedProxy netip.Prefix
	if value := os.Getenv("UPDATE_TRUSTED_PROXY_CIDR"); value != "" {
		trustedProxy, err = netip.ParsePrefix(value)
		if err != nil {
			return errors.New("invalid UPDATE_TRUSTED_PROXY_CIDR")
		}
	}
	data := setting("UPDATE_DATA_DIR", "./data")
	web := setting("UPDATE_WEB_DIR", "./web/dist")
	if _, err := os.Stat(filepath.Join(web, "index.html")); err != nil {
		return fmt.Errorf("locate built web UI: %w", err)
	}
	key, err := store.MasterKey(data)
	if err != nil {
		return err
	}
	db, err := store.Open(data)
	if err != nil {
		return err
	}
	defer db.Close()
	handler := httpapi.New(db, filepath.Join(data, "artifacts"), origin, key, trustedProxy, web)
	server := &http.Server{
		Addr: setting("UPDATE_LISTEN", "127.0.0.1:8080"), Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute,
		WriteTimeout: 6 * time.Minute, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", server.Addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	code, err := httpapi.PrepareSetupCode(ctx, db, time.Now())
	if err != nil {
		return fmt.Errorf("prepare administrator setup: %w", err)
	}
	if code != "" {
		log.Printf("Administrator setup code: %s", code)
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}()
	log.Printf("Release Dispatcher listening on %s", listener.Addr())
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-shutdownDone
	return nil
}

// openData opens the live data directory for a command that runs beside the service.
// It follows the startup order, so an existing database is never left without its master key.
func openData() (*store.Store, string, error) {
	data := setting("UPDATE_DATA_DIR", "./data")
	if _, err := store.MasterKey(data); err != nil {
		return nil, "", err
	}
	db, err := store.Open(data)
	return db, data, err
}

// resetAdmin recovers access when the administrator password or authenticator is lost.
func resetAdmin() error {
	db, _, err := openData()
	if err != nil {
		return err
	}
	defer db.Close()
	code, err := httpapi.ResetAdministrator(context.Background(), db, time.Now())
	if err != nil {
		return fmt.Errorf("reset administrator: %w", err)
	}
	fmt.Println("Administrator removed, two-step verification cleared and all sessions signed out.")
	fmt.Printf("Administrator setup code: %s\n", code)
	fmt.Println("Open the admin page within 10 minutes and create the administrator again with this code.")
	return nil
}

func collectArtifacts() error {
	db, data, err := openData()
	if err != nil {
		return err
	}
	defer db.Close()
	result, err := httpapi.CollectArtifacts(context.Background(), db, filepath.Join(data, "artifacts"), time.Now())
	if err != nil {
		return fmt.Errorf("collect artifacts: %w", err)
	}
	fmt.Printf("Removed %d unreferenced artifact files (%.1f MiB).\n", result.Removed, float64(result.Bytes)/(1<<20))
	return nil
}

// backup streams a tar archive to standard output; progress and warnings go to standard error.
func backup() error {
	if info, err := os.Stdout.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		return errors.New("redirect the backup to a file, for example: release-dispatcher backup > backup.tar")
	}
	db, data, err := openData()
	if err != nil {
		return err
	}
	defer db.Close()
	out := bufio.NewWriterSize(os.Stdout, 1<<20)
	if err := db.Backup(context.Background(), data, out, func(message string) { log.Print("Warning: " + message) }); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if err := out.Flush(); err != nil {
		return err
	}
	log.Print("Backup complete.")
	return nil
}

func setting(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func parseOrigin(value string) (string, error) {
	origin := strings.TrimSuffix(value, "/")
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(origin, "#") ||
		origin != u.Scheme+"://"+strings.ToLower(u.Host) {
		return "", errors.New("UPDATE_ORIGIN must be an origin without a path, using a lowercase hostname")
	}
	if u.Scheme == "https" || (u.Scheme == "http" && u.Hostname() == "localhost") {
		return origin, nil
	}
	return "", errors.New("UPDATE_ORIGIN must use HTTPS except on localhost")
}
