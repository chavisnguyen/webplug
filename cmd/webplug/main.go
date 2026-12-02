// webplug: a plug-in framework for websites that need a login (Slack, WhatsApp, ...).
// Keeps a real browser session (Camoufox) per account, has a web page for logging in, and serves each account
// as an MCP server at /mcp/<account>. This file only wires the parts together.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/chavisnguyen/webplug/connectors/slack"
	"github.com/chavisnguyen/webplug/internal/account"
	"github.com/chavisnguyen/webplug/internal/api"
	"github.com/chavisnguyen/webplug/internal/browser"
	"github.com/chavisnguyen/webplug/plug"
	"github.com/chavisnguyen/webplug/web"
)

// Adding a connector: write a package implementing plug.Connector, then add one line here.
func connectors() []plug.Connector {
	return []plug.Connector{slack.New()}
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "export":
			cliExport(os.Args[2:])
		case "import":
			cliImport(os.Args[2:])
		default:
			die(fmt.Errorf("unknown command %q (use: webplug | webplug export [file] | webplug import <file>)", os.Args[1]))
		}
		return
	}
	home, _ := os.UserHomeDir()
	dir := env("WEBPLUG_HOME", filepath.Join(home, ".webplug"))
	addr := env("WEBPLUG_ADDR", "127.0.0.1:3030")
	if !strings.HasPrefix(addr, "127.0.0.1:") && !strings.HasPrefix(addr, "localhost:") {
		die(fmt.Errorf("WEBPLUG_ADDR must be 127.0.0.1 or localhost, got %q", addr))
	}

	cf, err := browser.NewCamoufox(env("WEBPLUG_CAMOUFOX", filepath.Join(dir, "camoufox/Camoufox.app/Contents/MacOS/camoufox")))
	die(err)
	accounts, err := account.NewRegistry(account.FileStore{Root: filepath.Join(dir, "profiles")}, cf, connectors())
	die(err)
	srv := &api.Server{Accounts: accounts, UI: web.Dist(), Token: loadToken(dir)}

	go accounts.CheckAll() // learn which saved logins are still valid, so the UI can say so

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		accounts.CloseAll()
		cf.Stop()
		os.Exit(0)
	}()

	fmt.Printf("webplug: http://%s\n", addr)
	die(http.ListenAndServe(addr, srv.Handler()))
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
