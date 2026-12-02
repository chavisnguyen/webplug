package account

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config is the persisted part of an account.
type Config struct {
	Connector   string `json:"connector"`
	IdleMinutes int    `json:"idle_minutes,omitempty"` // close the browser after this many idle minutes (default 15)
	RatePerMin  int    `json:"rate_per_min,omitempty"` // max calls per minute (default 120)
}

func (c *Config) defaults() {
	if c.IdleMinutes <= 0 {
		c.IdleMinutes = 15
	}
	if c.RatePerMin <= 0 {
		c.RatePerMin = 120
	}
}

// Store holds the list of accounts and each account's browser data directory.
type Store interface {
	List() (map[string]Config, error)
	Save(name string, c Config) error
	Delete(name string) error // removes both the config and the browser data (the saved login session)
	DataDir(name string) string
}

// FileStore keeps <name>.json (config) and <name>/ (browser data) under Root.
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
