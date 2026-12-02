package browser

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	pw "github.com/mxschmitt/playwright-go"
)

// InstallWebKit downloads the Playwright driver and WebKit browser binary if not already cached.
func InstallWebKit() error {
	return pw.Install(&pw.RunOptions{Browsers: []string{"webkit"}})
}

// WebKit is a Launcher that runs Playwright's WebKit engine with a persistent profile directory.
// The underlying Playwright Node driver is started lazily on demand and stopped after a short idle
// period once all browser pages close, keeping idle memory minimal.
type WebKit struct {
	driverIdle time.Duration

	mu     sync.Mutex
	run    *pw.Playwright
	active int
	idle   *time.Timer
}

var _ Launcher = (*WebKit)(nil)

func NewWebKit() *WebKit {
	return &WebKit{driverIdle: 15 * time.Second}
}

func (w *WebKit) acquire() (*pw.Playwright, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.idle != nil {
		w.idle.Stop()
		w.idle = nil
	}
	if w.run == nil {
		run, err := pw.Run()
		if err != nil {
			if ierr := InstallWebKit(); ierr != nil {
				return nil, err
			}
			run, err = pw.Run()
			if err != nil {
				return nil, err
			}
		}
		w.run = run
	}
	w.active++
	return w.run, nil
}

func (w *WebKit) release() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.active > 0 {
		w.active--
	}
	if w.active == 0 && w.run != nil {
		if w.idle != nil {
			w.idle.Stop()
		}
		w.idle = time.AfterFunc(w.driverIdle, w.stopIdle)
	}
}

func (w *WebKit) stopIdle() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.active == 0 && w.run != nil {
		w.run.Stop()
		w.run = nil
	}
	w.idle = nil
}

func (w *WebKit) Stop() error {
	w.mu.Lock()
	if w.idle != nil {
		w.idle.Stop()
		w.idle = nil
	}
	run := w.run
	w.run = nil
	w.active = 0
	w.mu.Unlock()
	if run != nil {
		return run.Stop()
	}
	return nil
}

func (w *WebKit) Launch(profileDir string, headless bool) (Page, error) {
	run, err := w.acquire()
	if err != nil {
		return nil, err
	}
	ctx, err := run.WebKit.LaunchPersistentContext(profileDir, pw.BrowserTypeLaunchPersistentContextOptions{
		Headless: pw.Bool(headless),
	})
	if err != nil {
		w.release()
		return nil, err
	}
	// A persistent context already opens one blank page; reuse it. Calling NewPage here would
	// make a second window (visible during login).
	var p pw.Page
	if pages := ctx.Pages(); len(pages) > 0 {
		p = pages[0]
	} else if p, err = ctx.NewPage(); err != nil {
		ctx.Close()
		w.release()
		return nil, err
	}
	return &webkitPage{owner: w, ctx: ctx, page: p}, nil
}

type webkitPage struct {
	owner     *WebKit
	ctx       pw.BrowserContext
	page      pw.Page
	closeOnce sync.Once
	closeErr  error
}

func (p *webkitPage) Goto(url string) error {
	_, err := p.page.Goto(url, pw.PageGotoOptions{
		WaitUntil: pw.WaitUntilStateDomcontentloaded,
		Timeout:   pw.Float(30000),
	})
	return err
}
func (p *webkitPage) Evaluate(expr string, arg ...any) (any, error) {
	return p.page.Evaluate(expr, arg...)
}
func (p *webkitPage) StorageState() ([]byte, error) {
	st, err := p.ctx.StorageState()
	if err != nil {
		return nil, err
	}
	return json.Marshal(st)
}

// SetStorageState loads a state saved by StorageState (the library reads it from a file, so use a private temp one).
func (p *webkitPage) SetStorageState(state []byte) error {
	f, err := os.CreateTemp("", "webplug-state-*.json") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(state); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return p.ctx.SetStorageState(f.Name())
}

func (p *webkitPage) URL() string                 { return p.page.URL() }
func (p *webkitPage) Screenshot() ([]byte, error) { return p.page.Screenshot() }
func (p *webkitPage) Closed() bool                { return p.page.IsClosed() }
func (p *webkitPage) Close() error {
	p.closeOnce.Do(func() {
		p.closeErr = p.ctx.Close()
		p.owner.release()
	})
	return p.closeErr
}
