// Package browsertest is a fake browser for tests: it opens nothing and returns whatever the test says.
package browsertest

import "github.com/chavisnguyen/webplug/internal/browser"

type Page struct {
	OnEval func(expr string, arg []any) (any, error)
	Gone   bool // simulates the user closing the window
	Visits []string
	Loaded []string // storage states passed to SetStorageState
}

func (p *Page) Goto(url string) error { p.Visits = append(p.Visits, url); return nil }
func (p *Page) Evaluate(expr string, arg ...any) (any, error) {
	return p.OnEval(expr, arg)
}
func (p *Page) URL() string                   { return "about:fake" }
func (p *Page) Screenshot() ([]byte, error)   { return []byte("png"), nil }
func (p *Page) StorageState() ([]byte, error) { return []byte(`{"cookies":[],"origins":[]}`), nil }
func (p *Page) SetStorageState(state []byte) error {
	p.Loaded = append(p.Loaded, string(state))
	return nil
}
func (p *Page) Closed() bool { return p.Gone }
func (p *Page) Close() error { return nil }

type Launcher struct {
	Page     *Page
	Launches int
	Headless []bool
	Err      error // when set, Launch fails with it
}

var _ browser.Launcher = (*Launcher)(nil)

func (l *Launcher) Launch(dir string, headless bool) (browser.Page, error) {
	if l.Err != nil {
		return nil, l.Err
	}
	l.Launches++
	l.Page.Gone = false // a launch is a new browser: it is not the one that died
	l.Headless = append(l.Headless, headless)
	return l.Page, nil
}
