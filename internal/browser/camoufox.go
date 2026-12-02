package browser

import (
	pw "github.com/mxschmitt/playwright-go"
)

// Camoufox is a Launcher that runs a hardened, anti-fingerprinting Firefox through Playwright.
type Camoufox struct {
	run        *pw.Playwright
	executable string
}

var _ Launcher = (*Camoufox)(nil)

func NewCamoufox(executable string) (*Camoufox, error) {
	if err := pw.Install(&pw.RunOptions{SkipInstallBrowsers: true}); err != nil {
		return nil, err
	}
	run, err := pw.Run()
	if err != nil {
		return nil, err
	}
	return &Camoufox{run: run, executable: executable}, nil
}

func (c *Camoufox) Stop() error { return c.run.Stop() }

func (c *Camoufox) Launch(profileDir string, headless bool) (Page, error) {
	ctx, err := c.run.Firefox.LaunchPersistentContext(profileDir, pw.BrowserTypeLaunchPersistentContextOptions{
		ExecutablePath: pw.String(c.executable),
		Headless:       pw.Bool(headless),
	})
	if err != nil {
		return nil, err
	}
	// A persistent context already opens one blank page; reuse it. Calling NewPage here would
	// make a second window (visible during login).
	var p pw.Page
	if pages := ctx.Pages(); len(pages) > 0 {
		p = pages[0]
	} else if p, err = ctx.NewPage(); err != nil {
		ctx.Close()
		return nil, err
	}
	return &camoufoxPage{ctx: ctx, page: p}, nil
}

type camoufoxPage struct {
	ctx  pw.BrowserContext
	page pw.Page
}

func (p *camoufoxPage) Goto(url string) error {
	_, err := p.page.Goto(url, pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded})
	return err
}
func (p *camoufoxPage) Evaluate(expr string, arg ...any) (any, error) {
	return p.page.Evaluate(expr, arg...)
}
func (p *camoufoxPage) URL() string                 { return p.page.URL() }
func (p *camoufoxPage) Screenshot() ([]byte, error) { return p.page.Screenshot() }
func (p *camoufoxPage) Closed() bool                { return p.page.IsClosed() }
func (p *camoufoxPage) Close() error                { return p.ctx.Close() }
