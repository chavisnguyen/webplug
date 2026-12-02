// webplug: khung cắm connector cho các website cần đăng nhập (Slack, WhatsApp, ...).
// Giữ phiên trình duyệt thật (Camoufox) theo tài khoản, có trang web để đăng nhập, và phục vụ mỗi tài khoản
// thành một MCP server tại /mcp/<tài khoản>. Connector chỉ cần cài interface trong package plug.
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
	"github.com/chavisnguyen/webplug/plug"
	pw "github.com/mxschmitt/playwright-go"
)

// Thêm connector mới: viết package theo interface plug.Connector rồi thêm một dòng vào đây.
func connectors() []plug.Connector {
	return []plug.Connector{slack.New()}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	home, _ := os.UserHomeDir()
	dir := env("WEBPLUG_HOME", filepath.Join(home, ".webplug"))
	addr := env("WEBPLUG_ADDR", "127.0.0.1:3030")
	if !strings.HasPrefix(addr, "127.0.0.1:") && !strings.HasPrefix(addr, "localhost:") {
		die(fmt.Errorf("WEBPLUG_ADDR phải là 127.0.0.1 hoặc localhost, nhận %q", addr))
	}
	token := loadToken(dir)

	die(pw.Install(&pw.RunOptions{SkipInstallBrowsers: true}))
	run, err := pw.Run()
	die(err)
	m := &Manager{
		dir:        dir,
		camoufox:   env("WEBPLUG_CAMOUFOX", filepath.Join(dir, "camoufox/Camoufox.app/Contents/MacOS/camoufox")),
		pw:         run,
		connectors: map[string]plug.Connector{},
		profiles:   map[string]*Profile{},
	}
	for _, c := range connectors() {
		m.connectors[c.ID()] = c
	}
	m.load()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		m.closeAll()
		run.Stop()
		os.Exit(0)
	}()

	fmt.Printf("webplug: http://%s\n", addr)
	die(http.ListenAndServe(addr, m.routes(token)))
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
