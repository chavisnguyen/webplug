// webplug: a plug-in framework for websites that need a login (Slack, WhatsApp, ...).
// Keeps a real browser session (Playwright WebKit) per account, has a web page for logging in, and serves an
// MCP tool router at /mcp (plus per-account MCP at /mcp/<account>). This file only wires the parts together.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chavisnguyen/webplug/connectors/slack"
	"github.com/chavisnguyen/webplug/internal/account"
	"github.com/chavisnguyen/webplug/internal/api"
	"github.com/chavisnguyen/webplug/internal/browser"
	"github.com/chavisnguyen/webplug/plug"
	"github.com/chavisnguyen/webplug/web"
)

// Overridden at build time with: -ldflags "-X main.version=0.1.1"
var version = "0.1.1"

// Adding a connector: write a package implementing plug.Connector, then add one line here.
func connectors() []plug.Connector {
	return []plug.Connector{slack.New()}
}

func main() {
	log.SetFlags(log.LstdFlags)

	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		switch os.Args[1] {
		case "serve":
			serve(os.Args[2:])
		case "setup":
			die(cliSetup())
		case "version":
			fmt.Printf("webplug %s\n", version)
		case "export":
			cliExport(os.Args[2:])
		case "import":
			cliImport(os.Args[2:])
		case "help", "-h", "--help":
			usage()
		default:
			die(fmt.Errorf("unknown command %q (use: webplug [serve|setup|version|export|import])", os.Args[1]))
		}
		return
	}
	serve(os.Args[1:])
}

func usage() {
	fmt.Println(`usage:
  webplug [serve] [--addr 127.0.0.1:3030] [--home ~/.webplug]
  webplug setup
  webplug version
  webplug export [file]
  webplug import <file>`)
}

func cliSetup() error {
	log.Printf("installing Playwright driver and WebKit browser...")
	if err := browser.InstallWebKit(); err != nil {
		return err
	}
	log.Printf("setup complete")
	return nil
}

func serve(args []string) {
	home, _ := os.UserHomeDir()
	defDir := env("WEBPLUG_HOME", filepath.Join(home, ".webplug"))
	defAddr := env("WEBPLUG_ADDR", "127.0.0.1:3030")

	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addrFlag := fs.String("addr", defAddr, "listen address (must be loopback)")
	homeFlag := fs.String("home", defDir, "data directory (profiles, token)")
	_ = fs.Parse(args)

	addr := *addrFlag
	dir := *homeFlag
	if !isLoopbackAddr(addr) {
		die(fmt.Errorf("WEBPLUG_ADDR must be 127.0.0.1, localhost, or [::1], got %q", addr))
	}

	wk := browser.NewWebKit()
	accounts, err := account.NewRegistry(account.FileStore{Root: filepath.Join(dir, "profiles")}, wk, connectors())
	die(err)
	srv := &api.Server{Accounts: accounts, UI: web.Dist(), Token: loadToken(dir)}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	go accounts.CheckAll() // learn which saved logins are still valid, so the UI can say so

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		log.Printf("shutting down...")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
		accounts.CloseAll()
		_ = wk.Stop()
	}()

	log.Printf("webplug %s listening on http://%s (home=%s)", version, addr, dir)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		die(err)
	}
}

func isLoopbackAddr(addr string) bool {
	return strings.HasPrefix(addr, "127.0.0.1:") || strings.HasPrefix(addr, "localhost:") || strings.HasPrefix(addr, "[::1]:")
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// loadToken reads WEBPLUG_TOKEN or ~/.webplug/token, creating it (mode 0600) if missing.
func loadToken(dir string) string {
	if t := os.Getenv("WEBPLUG_TOKEN"); t != "" {
		return t
	}
	path := filepath.Join(dir, "token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		return strings.TrimSpace(string(b))
	}
	buf := make([]byte, 24)
	rand.Read(buf)
	t := hex.EncodeToString(buf)
	die(os.MkdirAll(dir, 0o700))
	die(os.WriteFile(path, []byte(t+"\n"), 0o600))
	return t
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
