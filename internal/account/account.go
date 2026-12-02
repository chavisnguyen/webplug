// Package account manages accounts: each account is a logged-in browser session of one connector.
package account

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/chavisnguyen/webplug/internal/browser"
	"github.com/chavisnguyen/webplug/plug"
)

type Status struct {
	Name      string `json:"name"`
	Connector string `json:"connector"`
	Open      bool   `json:"open"`
	LoggingIn bool   `json:"logging_in"`
	Tripped   string `json:"tripped"`
	LastUsed  string `json:"last_used"`
	Hits1m    int    `json:"requests_last_minute"`
	RatePerMn int    `json:"rate_per_min"`
	MCP       string `json:"mcp"`
	LastLogin string `json:"last_login"` // outcome of the last login attempt, e.g. "already logged in"
	Session   string `json:"session"`    // unknown | checking | logged_in | logged_out
}

// Session states: what we last learned about whether the saved login is still valid.
const (
	SessionUnknown   = "unknown"
	SessionChecking  = "checking"
	SessionLoggedIn  = "logged_in"
	SessionLoggedOut = "logged_out"
)

// Account combines three things: a connector (knows which site), a Launcher (opens the browser) and a Guard (protection).
// Account is a plug.Session: connectors call the web through it, and every call goes through the Guard.
type Account struct {
	Name string

	cfg      Config
	conn     plug.Connector
	launcher browser.Launcher
	dir      string
	guard    *Guard

	mu   sync.Mutex // guards the browser: every operation on the page goes through here
	page browser.Page
	idle *time.Timer

	smu       sync.Mutex // fast-read state; never held for long
	open      bool
	loggingIn bool
	loginStop chan struct{} // closed to cancel a login in progress
	lastLogin string
	session   string
	tools     []plug.Tool
}

var _ plug.Session = (*Account)(nil)

func newAccount(name string, cfg Config, conn plug.Connector, l browser.Launcher, dir string) *Account {
	cfg.defaults()
	return &Account{Name: name, cfg: cfg, conn: conn, launcher: l, dir: dir, guard: NewGuard(cfg.RatePerMin), session: SessionUnknown}
}

func (a *Account) Connector() string { return a.cfg.Connector }

func (a *Account) Status() Status {
	a.smu.Lock()
	open, logging, lastLogin, session := a.open, a.loggingIn, a.lastLogin, a.session
	a.smu.Unlock()
	s := Status{Name: a.Name, Connector: a.cfg.Connector, Open: open, LoggingIn: logging,
		Tripped: a.guard.Tripped(), Hits1m: a.guard.Recent(), RatePerMn: a.cfg.RatePerMin, MCP: "/mcp/" + a.Name,
		LastLogin: lastLogin, Session: session}
	if t := a.guard.LastUsed(); !t.IsZero() {
		s.LastUsed = t.Format(time.RFC3339)
	}
	return s
}

// Tools builds the connector's tools once for this account (the connector keeps its own per-account cache).
func (a *Account) Tools() []plug.Tool {
	a.smu.Lock()
	defer a.smu.Unlock()
	if a.tools == nil {
		a.tools = a.conn.Tools(a)
	}
	return a.tools
}

func (a *Account) Reset() { a.guard.Reset() }

// Close closes the browser (the login session stays on disk).
func (a *Account) Close() {
	a.cancelLogin() // a login in progress holds a.mu; ask it to stop instead of waiting for it
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeLocked()
}

func (a *Account) Screenshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.page == nil {
		return nil, errf(409, "browser is closed; not opening it just for a screenshot")
	}
	return a.page.Screenshot()
}

// ---- browser ----

func (a *Account) launch(headless bool) error {
	p, err := a.launcher.Launch(a.dir, headless)
	if err != nil {
		return err
	}
	a.page = p
	a.setOpen(true)
	if err := p.Goto(a.conn.StartURL()); err != nil {
		a.closeLocked()
		return err
	}
	return nil
}

func (a *Account) setOpen(v bool) { a.smu.Lock(); a.open = v; a.smu.Unlock() }

func (a *Account) setSession(v string) { a.smu.Lock(); a.session = v; a.smu.Unlock() }

// loggedIn runs the connector's login check on the open page and records the answer. An evaluation error
// (e.g. the page is navigating) says nothing about the session, so it leaves the recorded state alone.
func (a *Account) loggedIn() bool {
	v, err := a.page.Evaluate("(async()=>{return !!(" + a.conn.LoggedInJS() + ")})()")
	ok, _ := v.(bool)
	if err == nil {
		if ok {
			a.setSession(SessionLoggedIn)
		} else {
			a.setSession(SessionLoggedOut)
		}
	}
	return err == nil && ok
}

// Check makes the account ready and reports whether its saved login is still valid: it opens the browser if
// needed and runs the login check. A logged-in account is left running (resident), so calls need no startup;
// a logged-out one is closed. It does nothing if the account is busy (a login or a call holds the browser).
func (a *Account) Check() {
	if !a.mu.TryLock() {
		return
	}
	defer a.mu.Unlock()
	a.warmLocked()
}

// warmLocked opens the browser if needed, checks the login, and keeps the browser open only if logged in.
func (a *Account) warmLocked() {
	a.dropIfDead()
	if a.page == nil {
		a.setSession(SessionChecking)
		if err := a.launch(true); err != nil {
			log.Printf("check %s: could not open %s: %v", a.Name, a.conn.StartURL(), err)
			a.setSession(SessionUnknown)
			return
		}
	}
	if a.loggedIn() {
		a.armIdle()
	} else {
		a.closeLocked()
	}
}

// dropIfDead forgets a browser that died (crashed, or was killed) so the next use starts a fresh one.
func (a *Account) dropIfDead() {
	if a.page != nil && a.page.Closed() {
		a.page.Close()
		a.page = nil
		a.setOpen(false)
	}
}

// armIdle restarts the idle timer. With IdleMinutes 0 there is none: the browser stays running.
func (a *Account) armIdle() {
	if a.idle != nil {
		a.idle.Stop()
		a.idle = nil
	}
	if a.cfg.IdleMinutes > 0 {
		a.idle = time.AfterFunc(time.Duration(a.cfg.IdleMinutes)*time.Minute, a.Close)
	}
}

// ensure makes sure a logged-in browser is running; call with a.mu held.
func (a *Account) ensure() *Error {
	a.dropIfDead()
	if a.page == nil {
		if err := a.launch(true); err != nil {
			return errf(502, "%v", err)
		}
		if !a.loggedIn() {
			a.closeLocked()
			a.guard.Trip("not logged in or session expired")
			return errf(401, "not logged in: click Log in in the web UI")
		}
	}
	a.armIdle()
	return nil
}

// closeLocked closes the way a user leaves a page: go to about:blank, wait briefly, then close.
func (a *Account) closeLocked() {
	if a.idle != nil {
		a.idle.Stop()
		a.idle = nil
	}
	if a.page != nil {
		a.page.Goto("about:blank")
		time.Sleep(500 * time.Millisecond)
		a.page.Close()
	}
	a.page = nil
	a.setOpen(false)
}

// Login opens a visible window for the user to log in, and closes it once LoggedInJS is true (at most 10
// minutes). If the session turns out to be valid already it closes at once. The outcome is kept in
// Status().LastLogin so a failure is never silent.
func (a *Account) Login() error {
	a.smu.Lock()
	if a.loggingIn {
		a.smu.Unlock()
		return errf(409, "a login is already in progress")
	}
	a.loggingIn = true
	a.lastLogin = ""
	stop := make(chan struct{})
	a.loginStop = stop
	a.smu.Unlock()
	go a.runLogin(stop)
	return nil
}

func (a *Account) cancelLogin() {
	a.smu.Lock()
	if a.loginStop != nil {
		close(a.loginStop)
		a.loginStop = nil
	}
	a.smu.Unlock()
}

func (a *Account) runLogin(stop <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	outcome := ""
	defer func() {
		log.Printf("login %s: %s", a.Name, outcome)
		a.smu.Lock()
		a.loggingIn, a.lastLogin, a.loginStop = false, outcome, nil
		a.smu.Unlock()
	}()

	a.closeLocked()
	if err := a.launch(false); err != nil {
		outcome = fmt.Sprintf("could not open a window at %s: %v", a.conn.StartURL(), err)
		return
	}
	if a.loggedIn() { // the saved session was still valid after all
		a.guard.Reset()
		a.closeLocked()
		outcome = "already logged in"
		a.warmLocked()
		return
	}
	timeout := time.After(10 * time.Minute)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for outcome == "" {
		select {
		case <-stop:
			outcome = "cancelled"
		case <-timeout:
			outcome = "timed out after 10 minutes"
		case <-tick.C:
			if a.page == nil || a.page.Closed() {
				outcome = "window was closed before logging in"
			} else if a.loggedIn() {
				a.guard.Reset()
				outcome = "logged in"
			}
		}
	}
	a.closeLocked()
	if outcome == "logged in" || outcome == "already logged in" {
		a.warmLocked() // swap the visible window for a resident headless browser
	}
}

// ---- plug.Session ----

// do runs one operation on the page: breaker and rate limit first, then lock the browser; exactly once, no retry.
func (a *Account) do(op func(browser.Page) (any, error)) (any, *Error) {
	a.smu.Lock()
	logging := a.loggingIn
	a.smu.Unlock()
	if logging {
		return nil, errf(409, "login in progress, try again later")
	}
	if err := a.guard.Admit(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.ensure(); err != nil {
		return nil, err
	}
	out, err := op(a.page)
	if err != nil {
		return nil, errf(502, "%v", err)
	}
	if fr, ok := out.(plug.FetchRes); ok { // a dead session stops everything; nobody keeps calling
		if fr.Status == 401 || fr.Status == 403 {
			a.guard.Trip(fmt.Sprintf("HTTP %d", fr.Status))
		}
		for _, s := range a.conn.TripBody() {
			if s != "" && strings.Contains(fr.Body, s) {
				a.guard.Trip("response contains " + s)
				a.setSession(SessionLoggedOut)
				break
			}
		}
	}
	return out, nil
}

func (a *Account) Eval(expr string) (any, error) {
	v, err := a.do(func(p browser.Page) (any, error) {
		return p.Evaluate("(async()=>{return (" + expr + ")})()")
	})
	if err != nil { // avoid turning a nil *Error into a non-nil error
		return nil, err
	}
	return v, nil
}

// Fetch calls from inside the page: cookies, TLS and User-Agent are the real browser's.
func (a *Account) Fetch(in plug.FetchReq) (plug.FetchRes, error) {
	if in.Method == "" {
		in.Method = "GET"
	}
	hdr := map[string]any{} // playwright-go can only serialize map[string]any
	for k, v := range in.Headers {
		hdr[k] = v
	}
	v, err := a.do(func(p browser.Page) (any, error) {
		v, err := p.Evaluate(`async ([url, method, headers, body]) => {
			const r = await fetch(url, {method, headers, body: body || undefined, credentials: 'include'});
			return {status: r.status, body: await r.text()};
		}`, []any{in.URL, in.Method, hdr, in.Body})
		if err != nil {
			return nil, err
		}
		m, _ := v.(map[string]any)
		body, _ := m["body"].(string)
		return plug.FetchRes{Status: toInt(m["status"]), Body: body}, nil
	})
	if err != nil {
		return plug.FetchRes{}, err
	}
	return v.(plug.FetchRes), nil
}

// toInt: playwright-go returns a JS number as int or float64 depending on the value.
func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}
