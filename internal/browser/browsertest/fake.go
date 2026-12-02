// Package browsertest là trình duyệt giả cho test: không mở gì thật, trả dữ liệu do test quy định.
package browsertest

import "github.com/chavisnguyen/webplug/internal/browser"

type Page struct {
	OnEval func(expr string, arg []any) (any, error)
	Gone   bool // giả lập người dùng đóng cửa sổ
	Visits []string
}

func (p *Page) Goto(url string) error { p.Visits = append(p.Visits, url); return nil }
func (p *Page) Evaluate(expr string, arg ...any) (any, error) {
	return p.OnEval(expr, arg)
}
func (p *Page) URL() string                 { return "about:fake" }
func (p *Page) Screenshot() ([]byte, error) { return []byte("png"), nil }
func (p *Page) Closed() bool                { return p.Gone }
func (p *Page) Close() error                { return nil }

type Launcher struct {
	Page     *Page
	Launches int
	Headless []bool
}

var _ browser.Launcher = (*Launcher)(nil)

func (l *Launcher) Launch(dir string, headless bool) (browser.Page, error) {
	l.Launches++
	l.Headless = append(l.Headless, headless)
	return l.Page, nil
}
