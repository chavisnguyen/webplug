// browserd: giữ các phiên trình duyệt thật (Camoufox) theo profile, phục vụ qua HTTP trên 127.0.0.1.
// Không biết gì về site; mỗi MCP tự đăng ký profile của mình (PUT /v1/profiles/{name}).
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

	pw "github.com/mxschmitt/playwright-go"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	home, _ := os.UserHomeDir()
	dir := env("BROWSERD_HOME", filepath.Join(home, ".browserd"))
	addr := env("BROWSERD_ADDR", "127.0.0.1:3030")
	if !strings.HasPrefix(addr, "127.0.0.1:") && !strings.HasPrefix(addr, "localhost:") {
		die(fmt.Errorf("BROWSERD_ADDR phải là 127.0.0.1 hoặc localhost, nhận %q", addr))
	}
	token := loadToken(dir)

	die(pw.Install(&pw.RunOptions{SkipInstallBrowsers: true}))
	run, err := pw.Run()
	die(err)
	m := &Manager{
		dir:      dir,
		camoufox: env("BROWSERD_CAMOUFOX", filepath.Join(dir, "camoufox/Camoufox.app/Contents/MacOS/camoufox")),
		pw:       run,
		profiles: map[string]*Profile{},
	}
	die(m.load())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		m.closeAll()
		run.Stop()
		os.Exit(0)
	}()

	fmt.Printf("browserd nghe http://%s  (token: %s)\n", addr, filepath.Join(dir, "token"))
	die(http.ListenAndServe(addr, m.routes(token)))
}

// loadToken lấy từ BROWSERD_TOKEN hoặc ~/.browserd/token, tạo mới (0600) nếu chưa có.
func loadToken(dir string) string {
	if t := os.Getenv("BROWSERD_TOKEN"); t != "" {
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
