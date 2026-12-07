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
	Mode      string `json:"mode"`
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
	save     func(Config) error
	conn     plug.Connector
	launcher browser.Launcher
	dir      string
	guard    *Guard

	// mu guards the browser. Starting, closing and logging in take the write lock; calls only take the read lock,
	// so any number of calls run on the one page at the same time.
	mu   sync.RWMutex
	page browser.Page
	idle *time.Timer // guarded by smu (calls reset it while holding only the read lock)

	smu       sync.Mutex // fast-read state; never held for long
	open      bool
	loggingIn bool
	loginStop chan struct{} // closed to cancel a login in progress
	lastLogin string
	session   string
	tools     []plug.Tool
	removed   bool // set by Registry.Remove: never launch again (that would recreate the deleted profile)
}

var _ plug.Session = (*Account)(nil)

func newAccount(name string, cfg Config, conn plug.Connector, l browser.Launcher, dir string, save func(Config) error) *Account {
	cfg.defaults()
	return &Account{Name: name, cfg: cfg, save: save, conn: conn, launcher: l, dir: dir, guard: NewGuard(cfg.RatePerMin), session: SessionUnknown}
}

func (a *Account) Connector() string { return a.cfg.Connector }

func (a *Account) Mode() string {
	a.smu.Lock()
	defer a.smu.Unlock()
	return a.cfg.Mode
}

// SetMode switches the account between read_only and read_write and persists the config.
func (a *Account) SetMode(mode string) error {
	if mode != ModeReadOnly && mode != ModeReadWrite {
		return errf(400, "invalid mode %q (want %s or %s)", mode, ModeReadOnly, ModeReadWrite)
	}
	a.smu.Lock()
	cfg := a.cfg
	cfg.Mode = mode
	a.cfg.Mode = mode
	a.smu.Unlock()
	if a.save != nil {
		return a.save(cfg)
	}
	return nil
}

func (a *Account) Status() Status {
	a.smu.Lock()
	mode, open, logging, lastLogin, session := a.cfg.Mode, a.open, a.loggingIn, a.lastLogin, a.session
	a.smu.Unlock()
	s := Status{Name: a.Name, Connector: a.cfg.Connector, Mode: mode, Open: open, LoggingIn: logging,
		Tripped: a.guard.Tripped(), Hits1m: a.guard.Recent(), RatePerMn: a.cfg.RatePerMin, MCP: "/mcp/" + a.Name,
		LastLogin: lastLogin, Session: session}
	if t := a.guard.LastUsed(); !t.IsZero() {
		s.LastUsed = t.Format(time.RFC3339)
	}
	return s
}

// Tools builds the connector's tools once for this account, wrapping each handler with the read_only guardrail.
func (a *Account) Tools() []plug.Tool {
	a.smu.Lock()
	defer a.smu.Unlock()
	if a.tools == nil {
		raw := a.conn.Tools(a)
		wrapped := make([]plug.Tool, len(raw))
		for i, t := range raw {
			tool := t
			orig := tool.Handler
			tool.Handler = func(args map[string]any) (out string, err error) {
				start := time.Now()
				defer func() { audit(a.Name, tool, time.Since(start), err) }()
				if !tool.ReadOnly && a.Mode() != ModeReadWrite {
					return "", errf(403, "account %s is in read_only mode: enable write access in the web UI to run %s", a.Name, tool.Name)
				}
				return orig(args)
			}
			wrapped[i] = tool
		}
		a.tools = wrapped
	}
	return a.tools
}

// audit logs every tool call, whichever MCP endpoint it came through.
func audit(account string, t plug.Tool, dur time.Duration, err error) {
	access := "write"
	if t.ReadOnly {
		access = "read"
	}
	if err != nil {
		log.Printf("[audit] mcp account=%s tool=%s access=%s ok=false dur=%s err=%q", account, t.Name, access, dur.Round(time.Millisecond), err.Error())
		return
	}
	log.Printf("[audit] mcp account=%s tool=%s access=%s ok=true dur=%s", account, t.Name, access, dur.Round(time.Millisecond))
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
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.page == nil {
		return nil, errf(409, "browser is closed; not opening it just for a screenshot")
	}
	return a.page.Screenshot()
}

// ---- browser ----

func (a *Account) launch(headless bool) error {
	a.smu.Lock()
	removed := a.removed
	a.smu.Unlock()
	if removed {
		return errf(410, "account %s was deleted", a.Name)
	}
	p, err := a.launcher.Launch(a.dir, headless)
	if err != nil {
		return err
	}
	a.page = p
	a.setOpen(true)
	url := a.conn.StartURL() // a visible window is for logging in: it needs the real page
	if headless {
		url = a.conn.LightURL() // headless calls don't: skip the heavy web app
	}
	if err := p.Goto(url); err != nil {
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

// Check quietly finds out whether the saved login is still valid: it opens a browser for a moment (about a
// second) and closes it again, so an idle account holds no memory. It does nothing if the account is busy.
func (a *Account) Check() {
	if !a.mu.TryLock() {
		return
	}
	defer a.mu.Unlock()
	a.dropIfDead()
	if a.page != nil { // already open for a call: just look
		a.loggedIn()
		return
	}
	a.setSession(SessionChecking)
	if err := a.launch(true); err != nil {
		log.Printf("check %s: could not open %s: %v", a.Name, a.conn.StartURL(), err)
		a.setSession(SessionUnknown)
		return
	}
	a.loggedIn()
	a.closeLocked()
}

// dropIfDead forgets a browser that died (crashed, or was killed) so the next use starts a fresh one.
func (a *Account) dropIfDead() {
	if a.page != nil && a.page.Closed() {
		a.page.Close()
		a.page = nil
		a.setOpen(false)
	}
}

// idleUnit is the unit of IdleMinutes (a variable so tests can shorten it).
var idleUnit = time.Minute

// callTimeout bounds how long a single browser operation may run before being aborted.
var callTimeout = 60 * time.Second

// armIdle restarts the idle timer: a browser nobody uses is closed, so idle accounts cost no memory.
func (a *Account) armIdle() {
	a.smu.Lock()
	defer a.smu.Unlock()
	if a.idle != nil {
		a.idle.Stop()
	}
	a.idle = time.AfterFunc(time.Duration(a.cfg.IdleMinutes)*idleUnit, a.Close)
}

// start makes sure a logged-in browser is running. It takes the write lock, so it waits for calls in flight.
func (a *Account) start() *Error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dropIfDead()
	if a.page != nil {
		return nil
	}
	if err := a.launch(true); err != nil {
		return errf(502, "%v", err)
	}
	if !a.loggedIn() {
		a.closeLocked()
		a.guard.Trip("not logged in or session expired")
		return errf(401, "not logged in: click Log in in the web UI")
	}
	return nil
}

// closeLocked closes the browser cleanly (Playwright's persistent context flushes state on Close).
func (a *Account) closeLocked() {
	a.smu.Lock()
	if a.idle != nil {
		a.idle.Stop()
		a.idle = nil
	}
	a.smu.Unlock()
	if a.page != nil {
		a.page.Goto("about:blank")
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
}

// ExportState returns the session (cookies and local storage) of a running, logged-in account as JSON.
// Whoever holds it can act as this account, so treat it like a password.
func (a *Account) ExportState() ([]byte, error) {
	v, err := a.do(func(p browser.Page) (any, error) { return p.StorageState() })
	if err != nil {
		return nil, err
	}
	return v.([]byte), nil
}

// ImportState loads a session exported from another machine and checks that it is logged in. Not logged in
// (expired, or the site rejected it) is an error and leaves the browser closed.
func (a *Account) ImportState(state []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dropIfDead()
	if a.page == nil {
		if err := a.launch(true); err != nil {
			return errf(502, "%v", err)
		}
	}
	if err := a.page.SetStorageState(state); err != nil {
		a.closeLocked()
		return errf(400, "could not load the session: %v", err)
	}
	if err := a.page.Goto(a.conn.LightURL()); err != nil { // reload so the page sees the new storage
		a.closeLocked()
		return errf(502, "%v", err)
	}
	if !a.loggedIn() {
		a.closeLocked()
		return errf(401, "the imported session is not logged in (expired, or the site rejected it)")
	}
	a.guard.Reset()
	a.armIdle()
	return nil
}

// ---- plug.Session ----

// dropDead closes and clears the page if it still matches target (used after a timeout or crash).
func (a *Account) dropDead(target browser.Page) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.page != nil && (target == nil || a.page == target) {
		a.closeLocked()
	}
}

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

	// Run under the read lock so calls overlap. If there is no live browser (never started, idle-closed, or it
	// died) start one under the write lock and look again; a few rounds at most.
	var p browser.Page
	for round := 0; ; round++ {
		a.mu.RLock()
		if a.page != nil && !a.page.Closed() {
			p = a.page
			break
		}
		a.mu.RUnlock()
		if round >= 3 {
			return nil, errf(502, "the browser keeps closing")
		}
		if err := a.start(); err != nil {
			return nil, err
		}
	}
	a.armIdle()

	type opRes struct {
		out any
		err error
	}
	ch := make(chan opRes, 1)
	go func() {
		out, err := op(p)
		ch <- opRes{out, err}
	}()

	timer := time.NewTimer(callTimeout)
	defer timer.Stop()

	var out any
	var err error
	var timedOut bool
	select {
	case r := <-ch:
		out, err = r.out, r.err
	case <-timer.C:
		timedOut = true
		err = fmt.Errorf("browser call timed out after %s", callTimeout)
	}
	a.mu.RUnlock()

	if timedOut || (err != nil && p.Closed()) {
		a.dropDead(p)
	}
	if err != nil {
		if timedOut {
			return nil, errf(504, "%v", err)
		}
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
