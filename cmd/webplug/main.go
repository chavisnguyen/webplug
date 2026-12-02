// webplug: khung cắm connector cho các website cần đăng nhập (Slack, WhatsApp, ...).
// Giữ phiên trình duyệt thật (Camoufox) theo tài khoản, có trang web để đăng nhập, và phục vụ mỗi tài khoản
// thành một MCP server tại /mcp/<tài khoản>. File này chỉ nối các phần lại với nhau.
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

// Thêm connector mới: viết package theo interface plug.Connector rồi thêm một dòng vào đây.
func connectors() []plug.Connector {
	return []plug.Connector{slack.New()}
}

func main() {
	home, _ := os.UserHomeDir()
	dir := env("WEBPLUG_HOME", filepath.Join(home, ".webplug"))
	addr := env("WEBPLUG_ADDR", "127.0.0.1:3030")
	if !strings.HasPrefix(addr, "127.0.0.1:") && !strings.HasPrefix(addr, "localhost:") {
		die(fmt.Errorf("WEBPLUG_ADDR phải là 127.0.0.1 hoặc localhost, nhận %q", addr))
	}

	cf, err := browser.NewCamoufox(env("WEBPLUG_CAMOUFOX", filepath.Join(dir, "camoufox/Camoufox.app/Contents/MacOS/camoufox")))
	die(err)
	accounts, err := account.NewRegistry(account.FileStore{Root: filepath.Join(dir, "profiles")}, cf, connectors())
	die(err)
	srv := &api.Server{Accounts: accounts, UI: web.Dist(), Token: loadToken(dir)}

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

// loadToken lấy từ WEBPLUG_TOKEN hoặc ~/.webplug/token, tạo mới (0600) nếu chưa có.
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
		fmt.Fprintln(os.Stderr, "lỗi:", err)
		os.Exit(1)
	}
}
