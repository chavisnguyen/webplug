package account

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/chavisnguyen/webplug/internal/browser"
	"github.com/chavisnguyen/webplug/plug"
)

// Registry holds the connectors and the accounts. It depends on the Store and Launcher interfaces,
// so it can be tested without a disk or a real browser.
type Registry struct {
	store      Store
	launcher   browser.Launcher
	connectors map[string]plug.Connector

	mu       sync.Mutex
	accounts map[string]*Account
}

func NewRegistry(store Store, l browser.Launcher, conns []plug.Connector) (*Registry, error) {
	r := &Registry{store: store, launcher: l, connectors: map[string]plug.Connector{}, accounts: map[string]*Account{}}
	for _, c := range conns {
		r.connectors[c.ID()] = c
	}
	saved, err := store.List()
	if err != nil {
		return nil, err
	}
	for name, cfg := range saved {
		conn := r.connectors[cfg.Connector]
		if conn == nil {
			fmt.Fprintf(os.Stderr, "skipping %s: no connector %q\n", name, cfg.Connector)
			continue
		}
		accName := name
		r.accounts[name] = newAccount(name, cfg, conn, l, store.DataDir(name), func(c Config) error {
			return store.Save(accName, c)
		})
	}
	return r, nil
}

func (r *Registry) Connectors() []plug.Connector {
	out := make([]plug.Connector, 0, len(r.connectors))
	for _, c := range r.connectors {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func (r *Registry) Get(name string) *Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.accounts[name]
}

// All returns every account, sorted by name.
func (r *Registry) All() []*Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*Account, 0, len(r.accounts))
	for _, a := range r.accounts {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) AccountsOf(connID string) []*Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*Account
	for _, a := range r.accounts {
		if a.Connector() == connID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Create adds an account for a connector; short "mm" becomes "slack-mm".
func (r *Registry) Create(connID, short string) (*Account, error) {
	conn := r.connectors[connID]
	if conn == nil {
		return nil, errf(404, "no connector %q", connID)
	}
	name := fullName(connID, short)
	if !validName(name) || name == connID+"-" {
		return nil, errf(400, "name may only contain a-z 0-9 - _")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.accounts[name] != nil {
		return nil, errf(409, "account %s already exists", name)
	}
	cfg := Config{Connector: connID}
	if err := r.store.Save(name, cfg); err != nil {
		return nil, err
	}
	a := newAccount(name, cfg, conn, r.launcher, r.store.DataDir(name), func(c Config) error {
		return r.store.Save(name, c)
	})
	r.accounts[name] = a
	return a, nil
}

// Ensure returns the named account, creating it if it does not exist.
func (r *Registry) Ensure(connID, name string) (*Account, error) {
	if a := r.Get(fullName(connID, name)); a != nil {
		return a, nil
	}
	return r.Create(connID, name)
}

// fullName: short "MM" becomes "slack-mm"; "slack-mm" stays as is.
func fullName(connID, short string) string {
	name := strings.ToLower(strings.TrimSpace(short))
	if !strings.HasPrefix(name, connID+"-") {
		name = connID + "-" + name
	}
	return name
}

// Remove deletes an account and its entire saved login session.
func (r *Registry) Remove(name string) error {
	a := r.Get(name)
	if a == nil {
		return errf(404, "no account %q", name)
	}
	r.mu.Lock()
	delete(r.accounts, name)
	r.mu.Unlock()
	a.smu.Lock()
	a.removed = true // a call still in flight must not relaunch into the directory deleted below
	a.smu.Unlock()
	a.Close() // waits for calls holding the browser
	return r.store.Delete(name)
}

// CheckAll quietly checks every account's saved login, one after another. Each check opens a browser for about
// a second, so doing them in turn keeps the memory peak at one browser instead of one per account.
func (r *Registry) CheckAll() {
	for _, a := range r.All() {
		a.Check()
	}
}

func (r *Registry) CloseAll() {
	r.mu.Lock()
	all := make([]*Account, 0, len(r.accounts))
	for _, a := range r.accounts {
		all = append(all, a)
	}
	r.mu.Unlock()
	for _, a := range all {
		a.Close()
	}
}

func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
