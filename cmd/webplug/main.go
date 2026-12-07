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
	"github.com/chavisnguyen/webplug/internal/mcp"
	"github.com/chavisnguyen/webplug/plug"
	"github.com/chavisnguyen/webplug/web"
)

// Overridden at build time with: -ldflags "-X main.version=0.1.2"
var version = "0.1.2"

// Adding a connector: write a package implementing plug.Connector, then add one line here.
func connectors() []plug.Connector {
	return []plug.Connector{slack.New()}
}

func main() {
	log.SetFlags(log.LstdFlags)
	mcp.Version = version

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
  webplug export [--addr ...] [--home ...] [file]
  webplug import [--addr ...] [--home ...] <file>`)
}

func cliSetup() error {
	log.Printf("installing Playwright driver and WebKit browser...")
	if err := browser.InstallWebKit(); err != nil {
		return err
	}
	log.Printf("setup complete")
	return nil
}

// settings reads --addr and --home (defaults: WEBPLUG_ADDR, WEBPLUG_HOME) and returns the remaining arguments.
func settings(cmd string, args []string) (addr, dir string, rest []string) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	a := fs.String("addr", env("WEBPLUG_ADDR", "127.0.0.1:3030"), "listen address (must be loopback)")
	d := fs.String("home", env("WEBPLUG_HOME", filepath.Join(home, ".webplug")), "data directory (profiles, token)")
	_ = fs.Parse(args)
	return *a, *d, fs.Args()
}

func serve(args []string) {
	addr, dir, _ := settings("serve", args)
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

// readToken reads WEBPLUG_TOKEN or <dir>/token.
func readToken(dir string) (string, error) {
	if t := os.Getenv("WEBPLUG_TOKEN"); t != "" {
		return t, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "token"))
	if t := strings.TrimSpace(string(b)); err == nil && t != "" {
		return t, nil
	}
	return "", fmt.Errorf("no token in %s (is webplug running with this --home?)", dir)
}

// loadToken is readToken for the server: it creates the token (mode 0600) if missing.
func loadToken(dir string) string {
	if t, err := readToken(dir); err == nil {
		return t
	}
	path := filepath.Join(dir, "token")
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
