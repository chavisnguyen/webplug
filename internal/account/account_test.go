package account

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chavisnguyen/webplug/internal/browser/browsertest"
	"github.com/chavisnguyen/webplug/plug"
)

type dummy struct{ trip []string }

func (dummy) ID() string           { return "dummy" }
func (dummy) Name() string         { return "Dummy" }
func (dummy) StartURL() string     { return "https://example.test/app" }
func (dummy) LightURL() string     { return "https://example.test/light" }
func (dummy) LoggedInJS() string   { return "LOGGEDIN" }
func (d dummy) TripBody() []string { return d.trip }
func (dummy) Tools(plug.Session) []plug.Tool {
	return []plug.Tool{
		{Name: "hello", ReadOnly: true, Handler: func(map[string]any) (string, error) { return "hi", nil }},
		{Name: "post", ReadOnly: false, Handler: func(map[string]any) (string, error) { return "posted", nil }},
	}
}

// fake page: LOGGEDIN → loggedIn; fetch → the status/body the test chooses.
func fakeWeb(loggedIn bool, status int, body string) *browsertest.Page {
	return &browsertest.Page{OnEval: func(expr string, arg []any) (any, error) {
		switch {
		case strings.Contains(expr, "LOGGEDIN"):
			return loggedIn, nil
		case strings.Contains(expr, "fetch("):
			return map[string]any{"status": status, "body": body}, nil
		}
		return "evaluated", nil
	}}
}

func newTestAccount(t *testing.T, conn plug.Connector, page *browsertest.Page) (*Account, *browsertest.Launcher) {
	t.Helper()
	l := &browsertest.Launcher{Page: page}
	reg, err := NewRegistry(FileStore{Root: t.TempDir()}, l, []plug.Connector{conn})
	if err != nil {
		t.Fatal(err)
	}
	a, err := reg.Create("dummy", "a")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a, l
}

func TestGuard(t *testing.T) {
	g := NewGuard(2)
	for i := 0; i < 2; i++ {
		if err := g.Admit(); err != nil {
			t.Fatalf("call %d should pass: %v", i, err)
		}
	}
	if err := g.Admit(); err == nil || err.Code != 429 {
		t.Fatalf("call 3 should be 429, got %v", err)
	}
	g.hits = nil
	g.Trip("test")
	if err := g.Admit(); err == nil || err.Code != 409 {
		t.Fatalf("open breaker should be 409, got %v", err)
	}
	g.Reset()
	if err := g.Admit(); err != nil {
		t.Fatalf("after reset it should pass: %v", err)
	}
}

func TestFetchOK(t *testing.T) {
	a, l := newTestAccount(t, dummy{}, fakeWeb(true, 200, "ok"))
	res, err := a.Fetch(plug.FetchReq{URL: "/x"})
	if err != nil || res.Status != 200 || res.Body != "ok" {
		t.Fatalf("fetch sai: %+v %v", res, err)
	}
	if l.Launches != 1 || !l.Headless[0] || l.Page.Visits[0] != "https://example.test/light" {
		t.Fatalf("should open headless exactly once, on the light page: %+v %v", l, l.Page.Visits)
	}
	a.Fetch(plug.FetchReq{URL: "/y"})
	if l.Launches != 1 {
		t.Fatal("the second call must reuse the open browser")
	}
}

func TestTripsOnHTTP403(t *testing.T) {
	a, _ := newTestAccount(t, dummy{}, fakeWeb(true, 403, ""))
	if res, err := a.Fetch(plug.FetchReq{URL: "/x"}); err != nil || res.Status != 403 {
		t.Fatalf("the first call still returns a result: %+v %v", res, err)
	}
	_, err := a.Fetch(plug.FetchReq{URL: "/x"})
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != 409 {
		t.Fatalf("after a 403 the breaker must block (409), got %v", err)
	}
	if a.Status().Tripped == "" {
		t.Fatal("Status must report tripped")
	}
	a.Reset()
	if _, err := a.Fetch(plug.FetchReq{URL: "/x"}); err != nil {
		t.Fatalf("after Reset calls must work again: %v", err)
	}
}

func TestTripsOnBodyMarker(t *testing.T) {
	a, _ := newTestAccount(t, dummy{trip: []string{"invalid_auth"}}, fakeWeb(true, 200, `{"ok":false,"error":"invalid_auth"}`))
	a.Fetch(plug.FetchReq{URL: "/x"})
	if _, err := a.Fetch(plug.FetchReq{URL: "/x"}); err == nil {
		t.Fatal("a body containing invalid_auth must trip the breaker")
	}
}

func TestNotLoggedIn(t *testing.T) {
	a, l := newTestAccount(t, dummy{}, fakeWeb(false, 200, ""))
	_, err := a.Eval("1")
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != 401 {
		t.Fatalf("not logged in should be 401, got %v", err)
	}
	if a.Status().Open {
		t.Fatal("the browser must close when not logged in")
	}
	_ = l
}

// waitFor polls until cond is true or the deadline passes.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 600; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func TestLoginAlreadyValidClosesAtOnce(t *testing.T) {
	a, l := newTestAccount(t, dummy{}, fakeWeb(true, 200, ""))
	if err := a.Login(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "login to finish", func() bool { return !a.Status().LoggingIn })
	if st := a.Status(); st.LastLogin != "already logged in" || st.Open || st.Session != SessionLoggedIn {
		t.Fatalf("want 'already logged in' and a closed browser, got %+v", st)
	}
	if len(l.Headless) != 1 || l.Headless[0] {
		t.Fatalf("want exactly one visible window, got %v", l.Headless)
	}
}

func TestLoginOpensWindowAndClosesWhenLoggedIn(t *testing.T) {
	checks := 0
	page := &browsertest.Page{OnEval: func(expr string, arg []any) (any, error) {
		checks++
		return checks > 1, nil // right after opening: not logged in; the next poll: logged in
	}}
	a, l := newTestAccount(t, dummy{}, page)
	if err := a.Login(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "login to finish", func() bool { return !a.Status().LoggingIn })
	if st := a.Status(); st.LastLogin != "logged in" || st.Open || st.Session != SessionLoggedIn {
		t.Fatalf("want 'logged in' and a closed browser, got %+v", st)
	}
	if len(l.Headless) != 1 || l.Headless[0] {
		t.Fatalf("want exactly one visible window, got %v", l.Headless)
	}
	if page.Visits[0] != "https://example.test/app" {
		t.Fatalf("the visible login window must open the real start page, got %v", page.Visits)
	}
}

// A login that waits for the user must not block shutdown: Close cancels it promptly.
func TestCloseCancelsLoginInProgress(t *testing.T) {
	a, _ := newTestAccount(t, dummy{}, fakeWeb(false, 200, "")) // never logs in
	if err := a.Login(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the visible window to open", func() bool { return a.Status().Open })
	done := make(chan struct{})
	go func() { a.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked on a login in progress")
	}
	waitFor(t, "login to finish", func() bool { return !a.Status().LoggingIn })
	if got := a.Status().LastLogin; got != "cancelled" {
		t.Fatalf("want 'cancelled', got %q", got)
	}
}

func TestLoginLaunchFailureIsReported(t *testing.T) {
	a, l := newTestAccount(t, dummy{}, fakeWeb(true, 200, ""))
	l.Err = errors.New("profile is locked")
	if err := a.Login(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "login to finish", func() bool { return !a.Status().LoggingIn })
	if got := a.Status().LastLogin; !strings.Contains(got, "profile is locked") {
		t.Fatalf("a launch failure must be visible in LastLogin, got %q", got)
	}
}

func TestRegistry(t *testing.T) {
	l := &browsertest.Launcher{Page: fakeWeb(true, 200, "")}
	store := FileStore{Root: t.TempDir()}
	reg, _ := NewRegistry(store, l, []plug.Connector{dummy{}})
	if _, err := reg.Create("dummy", "Bad Name"); err == nil {
		t.Fatal("a bad name must be rejected")
	}
	if _, err := reg.Create("nope", "a"); err == nil {
		t.Fatal("an unknown connector must be rejected")
	}
	a, err := reg.Create("dummy", "a")
	if err != nil || a.Name != "dummy-a" {
		t.Fatalf("should create dummy-a: %v %v", a, err)
	}
	if _, err := reg.Create("dummy", "dummy-a"); err == nil {
		t.Fatal("a duplicate name must be rejected")
	}
	// restart: accounts are loaded from the Store
	reg2, _ := NewRegistry(store, l, []plug.Connector{dummy{}})
	if reg2.Get("dummy-a") == nil {
		t.Fatal("must reload the saved account")
	}
	held := reg2.Get("dummy-a") // e.g. a call that looked the account up just before the delete
	if err := reg2.Remove("dummy-a"); err != nil || reg2.Get("dummy-a") != nil {
		t.Fatalf("should be able to delete: %v", err)
	}
	before := l.Launches
	if _, err := held.Eval("1"); err == nil || l.Launches != before {
		t.Fatalf("a deleted account must not relaunch its browser: err=%v launches=%d→%d", err, before, l.Launches)
	}
	if left, _ := store.List(); len(left) != 0 {
		t.Fatalf("Store must be empty after delete: %v", left)
	}
}

func TestToInt(t *testing.T) {
	if toInt(200) != 200 || toInt(float64(403)) != 403 || toInt("x") != 0 {
		t.Fatal("toInt sai")
	}
}

func TestCheckRecordsSessionState(t *testing.T) {
	in, _ := newTestAccount(t, dummy{}, fakeWeb(true, 200, ""))
	if got := in.Status().Session; got != SessionUnknown {
		t.Fatalf("a new account is %q, want unknown", got)
	}
	in.Check()
	if st := in.Status(); st.Session != SessionLoggedIn || st.Open {
		t.Fatalf("want logged_in with the browser closed again (nothing resident), got %+v", st)
	}

	out, _ := newTestAccount(t, dummy{}, fakeWeb(false, 200, ""))
	out.Check()
	if st := out.Status(); st.Session != SessionLoggedOut || st.Open {
		t.Fatalf("want logged_out with the browser closed, got %+v", st)
	}

	broken, l := newTestAccount(t, dummy{}, fakeWeb(true, 200, ""))
	l.Err = errors.New("profile is locked")
	broken.Check()
	if got := broken.Status().Session; got != SessionUnknown {
		t.Fatalf("a check that could not run must stay unknown, got %q", got)
	}
}

// A page that errors while evaluating (e.g. mid-navigation) says nothing about the session.
func TestEvalErrorKeepsSessionState(t *testing.T) {
	page := fakeWeb(true, 200, "")
	a, _ := newTestAccount(t, dummy{}, page)
	a.Check()
	page.OnEval = func(string, []any) (any, error) { return nil, errors.New("navigating") }
	a.mu.Lock()
	a.page = page // pretend the browser is open
	a.loggedIn()
	a.page = nil
	a.mu.Unlock()
	if got := a.Status().Session; got != SessionLoggedIn {
		t.Fatalf("an evaluation error must not flip the state, got %q", got)
	}
}

func TestCheckAllChecksEveryAccount(t *testing.T) {
	l := &browsertest.Launcher{Page: fakeWeb(false, 200, "")}
	reg, _ := NewRegistry(FileStore{Root: t.TempDir()}, l, []plug.Connector{dummy{}})
	reg.Create("dummy", "a")
	reg.Create("dummy", "b")
	reg.CheckAll()
	if l.Launches != 2 {
		t.Fatalf("both accounts should be checked once, launches=%d", l.Launches)
	}
	for _, a := range reg.All() {
		if st := a.Status(); st.Session != SessionLoggedOut || st.Open {
			t.Fatalf("%s should be logged_out with the browser closed, got %+v", a.Name, st)
		}
	}
}

// A browser is reused between calls, replaced if it died, and closed once it has been idle.
func TestBrowserIsReusedReplacedAndClosedWhenIdle(t *testing.T) {
	idleUnit = 10 * time.Millisecond // IdleMinutes (5) becomes 50 ms
	t.Cleanup(func() { idleUnit = time.Minute })

	page := fakeWeb(true, 200, "ok")
	a, l := newTestAccount(t, dummy{}, page)
	a.Fetch(plug.FetchReq{URL: "/x"})
	a.Fetch(plug.FetchReq{URL: "/y"})
	if l.Launches != 1 {
		t.Fatalf("calls in a burst must share one browser, launches=%d", l.Launches)
	}
	waitFor(t, "the idle browser to close", func() bool { return !a.Status().Open })

	a.Fetch(plug.FetchReq{URL: "/z"}) // starts again on demand
	if l.Launches != 2 {
		t.Fatalf("a closed browser must start again on demand, launches=%d", l.Launches)
	}
	page.Gone = true // the browser died
	if _, err := a.Fetch(plug.FetchReq{URL: "/w"}); err != nil {
		t.Fatalf("a call after a crash must start a fresh browser: %v", err)
	}
	if l.Launches != 3 {
		t.Fatalf("the dead browser must be replaced, launches=%d", l.Launches)
	}
}

// Calls share the one browser and run at the same time. Each fetch is held until all four are inside, so this
// test cannot pass if calls were queued one behind another.
func TestCallsRunInParallelOnOneBrowser(t *testing.T) {
	var inflight int32
	release := make(chan struct{})
	page := &browsertest.Page{OnEval: func(expr string, arg []any) (any, error) {
		switch {
		case strings.Contains(expr, "LOGGEDIN"):
			return true, nil
		case strings.Contains(expr, "fetch("):
			atomic.AddInt32(&inflight, 1)
			<-release
			return map[string]any{"status": 200, "body": "ok"}, nil
		}
		return nil, nil
	}}
	a, l := newTestAccount(t, dummy{}, page)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := a.Fetch(plug.FetchReq{URL: "/x"}); err != nil {
				t.Error(err)
			}
		}()
	}
	waitFor(t, "four calls inside the page at once", func() bool { return atomic.LoadInt32(&inflight) == 4 })
	close(release)
	wg.Wait()
	if l.Launches != 1 {
		t.Fatalf("parallel calls must share one browser, launches=%d", l.Launches)
	}
}

// Closing the browser waits for calls still running instead of pulling the page out from under them.
func TestCloseWaitsForCallsInFlight(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	page := &browsertest.Page{OnEval: func(expr string, arg []any) (any, error) {
		switch {
		case strings.Contains(expr, "LOGGEDIN"):
			return true, nil
		case strings.Contains(expr, "fetch("):
			close(started)
			<-release
			return map[string]any{"status": 200, "body": "ok"}, nil
		}
		return nil, nil
	}}
	a, _ := newTestAccount(t, dummy{}, page)
	result := make(chan error, 1)
	go func() { _, err := a.Fetch(plug.FetchReq{URL: "/x"}); result <- err }()
	<-started

	closed := make(chan struct{})
	go func() { a.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("Close returned while a call was still running")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatalf("the running call must finish normally: %v", err)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close never finished after the call ended")
	}
}

// A session exported elsewhere can be loaded here, and is only accepted if it really is logged in.
func TestImportStateLoadsSessionAndChecksLogin(t *testing.T) {
	page := &browsertest.Page{}
	page.OnEval = func(expr string, arg []any) (any, error) {
		return len(page.Loaded) > 0, nil // logged in only once a state has been loaded
	}
	a, _ := newTestAccount(t, dummy{}, page)
	if err := a.ImportState([]byte(`{"cookies":[]}`)); err != nil {
		t.Fatalf("a valid session must import: %v", err)
	}
	if st := a.Status(); st.Session != SessionLoggedIn || len(page.Loaded) != 1 || page.Loaded[0] != `{"cookies":[]}` {
		t.Fatalf("want logged_in with the state loaded once, got %+v loaded=%v", st, page.Loaded)
	}

	rejected := &browsertest.Page{OnEval: func(string, []any) (any, error) { return false, nil }} // the site does not accept it
	b, _ := newTestAccount(t, dummy{}, rejected)
	err := b.ImportState([]byte(`{}`))
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != 401 {
		t.Fatalf("a rejected session must be a 401, got %v", err)
	}
	if st := b.Status(); st.Open || st.Session != SessionLoggedOut {
		t.Fatalf("a rejected session must leave the browser closed and the account logged out, got %+v", st)
	}
}

func TestExportStateReturnsTheSession(t *testing.T) {
	a, _ := newTestAccount(t, dummy{}, fakeWeb(true, 200, ""))
	state, err := a.ExportState()
	if err != nil || !strings.Contains(string(state), `"cookies"`) {
		t.Fatalf("export must return the storage state, got %q %v", state, err)
	}
}

func TestReadOnlyGuardrailAndModePersistence(t *testing.T) {
	l := &browsertest.Launcher{Page: fakeWeb(true, 200, "")}
	store := FileStore{Root: t.TempDir()}
	reg, err := NewRegistry(store, l, []plug.Connector{dummy{}})
	if err != nil {
		t.Fatal(err)
	}
	a, err := reg.Create("dummy", "a")
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Status().Mode; got != ModeReadOnly {
		t.Fatalf("new account mode = %q, want %q", got, ModeReadOnly)
	}
	tools := a.Tools()
	if out, err := tools[0].Handler(nil); err != nil || out != "hi" {
		t.Fatalf("read-only tool should pass in read_only mode: %q %v", out, err)
	}
	_, err = tools[1].Handler(nil)
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != 403 {
		t.Fatalf("write tool must be blocked with 403 in read_only mode, got %v", err)
	}
	if err := a.SetMode("bogus"); err == nil {
		t.Fatal("invalid mode must fail")
	}
	if err := a.SetMode(ModeReadWrite); err != nil {
		t.Fatal(err)
	}
	if out, err := tools[1].Handler(nil); err != nil || out != "posted" {
		t.Fatalf("write tool must run in read_write mode: %q %v", out, err)
	}
	reg2, err := NewRegistry(store, l, []plug.Connector{dummy{}})
	if err != nil {
		t.Fatal(err)
	}
	if got := reg2.Get("dummy-a").Status().Mode; got != ModeReadWrite {
		t.Fatalf("reloaded account mode = %q, want %q", got, ModeReadWrite)
	}
}

func TestCallTimeoutDropsDeadBrowserAndRecovers(t *testing.T) {
	origTimeout := callTimeout
	callTimeout = 40 * time.Millisecond
	t.Cleanup(func() { callTimeout = origTimeout })

	var hangs atomic.Bool
	hangs.Store(true)
	page := &browsertest.Page{OnEval: func(expr string, arg []any) (any, error) {
		if strings.Contains(expr, "LOGGEDIN") {
			return true, nil
		}
		if hangs.Load() {
			time.Sleep(150 * time.Millisecond)
		}
		return "ok", nil
	}}
	a, l := newTestAccount(t, dummy{}, page)
	_, err := a.Eval("1")
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != 504 {
		t.Fatalf("timed-out call must return 504, got %v", err)
	}
	if a.Status().Open {
		t.Fatal("timed-out browser must be closed so the next call recovers cleanly")
	}
	hangs.Store(false)
	out, err := a.Eval("1")
	if err != nil || out != "ok" {
		t.Fatalf("call after timeout recovery must succeed: %v %v", out, err)
	}
	if l.Launches != 2 {
		t.Fatalf("expected relaunch after timeout, launches=%d", l.Launches)
	}
}

func TestEnsureNormalizesName(t *testing.T) {
	reg, _ := NewRegistry(FileStore{Root: t.TempDir()}, &browsertest.Launcher{Page: fakeWeb(true, 200, "")}, []plug.Connector{dummy{}})
	a, _ := reg.Create("dummy", "a")
	for _, n := range []string{"dummy-a", "DUMMY-A", " a "} {
		if got, err := reg.Ensure("dummy", n); err != nil || got != a {
			t.Fatalf("Ensure(%q) should return the existing dummy-a, got %v %v", n, got, err)
		}
	}
}
