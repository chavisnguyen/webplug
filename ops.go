package main

import (
	"net/http"
	"strings"

	pw "github.com/mxschmitt/playwright-go"
)

type FetchReq struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type FetchRes struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// run chạy một thao tác trên trang: cầu dao + tốc độ trước, khóa trình duyệt, đúng một lần, không retry.
func (p *Profile) run(w http.ResponseWriter, op func() (any, error)) {
	if code, err := p.admit(); err != nil {
		fail(w, code, err.Error())
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if code, err := p.ensure(); err != nil {
		fail(w, code, err.Error())
		return
	}
	out, err := op()
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	if fr, ok := out.(FetchRes); ok { // phiên chết thì dừng hẳn, không để MCP gọi tiếp
		if fr.Status == 401 || fr.Status == 403 {
			p.trip("HTTP " + http.StatusText(fr.Status))
		}
		for _, s := range p.Cfg.TripBody {
			if s != "" && strings.Contains(fr.Body, s) {
				p.trip("response chứa " + s)
				break
			}
		}
	}
	reply(w, 200, out)
}

func (p *Profile) gotoURL(u string) (any, error) {
	_, err := p.page.Goto(u, pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded})
	return map[string]string{"url": p.page.URL()}, err
}

// eval chạy một biểu thức JS (có thể async) trong trang, trả kết quả JSON.
func (p *Profile) eval(expr string) (any, error) {
	v, err := p.page.Evaluate("(async()=>{return (" + expr + ")})()")
	return map[string]any{"result": v}, err
}

// fetch gọi từ trong trang: cookie, TLS, UA đều là của trình duyệt thật.
func (p *Profile) fetch(in FetchReq) (any, error) {
	if in.Method == "" {
		in.Method = "GET"
	}
	hdr := map[string]any{} // playwright-go chỉ tuần tự hóa được map[string]any
	for k, v := range in.Headers {
		hdr[k] = v
	}
	v, err := p.page.Evaluate(`async ([url, method, headers, body]) => {
		const r = await fetch(url, {method, headers, body: body || undefined, credentials: 'include'});
		return {status: r.status, body: await r.text()};
	}`, []any{in.URL, in.Method, hdr, in.Body})
	if err != nil {
		return nil, err
	}
	m, _ := v.(map[string]any)
	body, _ := m["body"].(string)
	return FetchRes{Status: toInt(m["status"]), Body: body}, nil
}

// toInt: playwright-go trả số JS là int hoặc float64 tùy giá trị.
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
