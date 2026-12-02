package account

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config là phần lưu lại của một tài khoản.
type Config struct {
	Connector   string `json:"connector"`
	IdleMinutes int    `json:"idle_minutes,omitempty"` // tự đóng trình duyệt sau chừng này phút rảnh (mặc định 15)
	RatePerMin  int    `json:"rate_per_min,omitempty"` // tối đa lời gọi/phút (mặc định 120)
}

func (c *Config) defaults() {
	if c.IdleMinutes <= 0 {
		c.IdleMinutes = 15
	}
	if c.RatePerMin <= 0 {
		c.RatePerMin = 120
	}
}

// Store là nơi lưu danh sách tài khoản và thư mục dữ liệu trình duyệt của từng tài khoản.
type Store interface {
	List() (map[string]Config, error)
	Save(name string, c Config) error
	Delete(name string) error // xóa cả cấu hình lẫn dữ liệu trình duyệt (phiên đăng nhập)
	DataDir(name string) string
}

// FileStore lưu trong Root: <tên>.json là cấu hình, <tên>/ là dữ liệu trình duyệt.
type FileStore struct{ Root string }

var _ Store = FileStore{}

func (s FileStore) DataDir(name string) string { return filepath.Join(s.Root, name) }
func (s FileStore) cfg(name string) string     { return filepath.Join(s.Root, name+".json") }

func (s FileStore) List() (map[string]Config, error) {
	out := map[string]Config{}
	files, _ := filepath.Glob(filepath.Join(s.Root, "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var c Config
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out[strings.TrimSuffix(filepath.Base(f), ".json")] = c
	}
	return out, nil
}

func (s FileStore) Save(name string, c Config) error {
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(s.cfg(name), b, 0o600)
}

func (s FileStore) Delete(name string) error {
	os.Remove(s.cfg(name))
	return os.RemoveAll(s.DataDir(name))
}
