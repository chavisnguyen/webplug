package account

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chavisnguyen/webplug/internal/browser/browsertest"
	"github.com/chavisnguyen/webplug/plug"
)

type dummy struct{ trip []string }

func (dummy) ID() string           { return "dummy" }
func (dummy) Name() string         { return "Dummy" }
func (dummy) StartURL() string     { return "https://example.test/app" }
func (dummy) LoggedInJS() string   { return "LOGGEDIN" }
func (d dummy) TripBody() []string { return d.trip }
func (dummy) Tools(plug.Session) []plug.Tool {
	return []plug.Tool{{Name: "hello", Handler: func(map[string]any) (string, error) { return "hi", nil }}}
}

// page giả: LOGGEDIN → loggedIn; fetch → status/body do test quy định.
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
			t.Fatalf("lần %d phải qua: %v", i, err)
		}
	}
	if err := g.Admit(); err == nil || err.Code != 429 {
		t.Fatalf("lần 3 phải bị 429, nhận %v", err)
	}
	g.hits = nil
	g.Trip("test")
	if err := g.Admit(); err == nil || err.Code != 409 {
		t.Fatalf("cầu dao nhảy phải 409, nhận %v", err)
	}
	g.Reset()
	if err := g.Admit(); err != nil {
		t.Fatalf("sau reset phải qua: %v", err)
	}
}

func TestFetchOK(t *testing.T) {
	a, l := newTestAccount(t, dummy{}, fakeWeb(true, 200, "ok"))
	res, err := a.Fetch(plug.FetchReq{URL: "/x"})
	if err != nil || res.Status != 200 || res.Body != "ok" {
		t.Fatalf("fetch sai: %+v %v", res, err)
	}
	if l.Launches != 1 || !l.Headless[0] || l.Page.Visits[0] != "https://example.test/app" {
		t.Fatalf("phải mở headless đúng 1 lần ở StartURL: %+v %v", l, l.Page.Visits)
	}
	a.Fetch(plug.FetchReq{URL: "/y"})
	if l.Launches != 1 {
		t.Fatal("lời gọi thứ hai phải dùng lại trình duyệt đang mở")
	}
}

func TestTripsOnHTTP403(t *testing.T) {
	a, _ := newTestAccount(t, dummy{}, fakeWeb(true, 403, ""))
	if res, err := a.Fetch(plug.FetchReq{URL: "/x"}); err != nil || res.Status != 403 {
		t.Fatalf("lời gọi đầu vẫn trả kết quả: %+v %v", res, err)
	}
	_, err := a.Fetch(plug.FetchReq{URL: "/x"})
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != 409 {
		t.Fatalf("sau 403 cầu dao phải chặn (409), nhận %v", err)
	}
	if a.Status().Tripped == "" {
		t.Fatal("Status phải báo tripped")
	}
	a.Reset()
	if _, err := a.Fetch(plug.FetchReq{URL: "/x"}); err != nil {
		t.Fatalf("sau Reset phải gọi lại được: %v", err)
	}
}

func TestTripsOnBodyMarker(t *testing.T) {
	a, _ := newTestAccount(t, dummy{trip: []string{"invalid_auth"}}, fakeWeb(true, 200, `{"ok":false,"error":"invalid_auth"}`))
	a.Fetch(plug.FetchReq{URL: "/x"})
	if _, err := a.Fetch(plug.FetchReq{URL: "/x"}); err == nil {
		t.Fatal("body chứa invalid_auth phải làm cầu dao nhảy")
	}
}

func TestNotLoggedIn(t *testing.T) {
	a, l := newTestAccount(t, dummy{}, fakeWeb(false, 200, ""))
	_, err := a.Eval("1")
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != 401 {
		t.Fatalf("chưa đăng nhập phải 401, nhận %v", err)
	}
	if a.Status().Open {
		t.Fatal("phải đóng trình duyệt khi chưa đăng nhập")
	}
	_ = l
}

func TestLoginClosesWhenLoggedIn(t *testing.T) {
	a, l := newTestAccount(t, dummy{}, fakeWeb(true, 200, ""))
	if err := a.Login(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && a.Status().LoggingIn; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if a.Status().LoggingIn || a.Status().Open {
		t.Fatalf("đăng nhập xong phải tự đóng: %+v", a.Status())
	}
	if len(l.Headless) != 1 || l.Headless[0] {
		t.Fatalf("login phải mở cửa sổ có giao diện: %v", l.Headless)
	}
}

func TestRegistry(t *testing.T) {
	l := &browsertest.Launcher{Page: fakeWeb(true, 200, "")}
	store := FileStore{Root: t.TempDir()}
	reg, _ := NewRegistry(store, l, []plug.Connector{dummy{}})
	if _, err := reg.Create("dummy", "Bad Name"); err == nil {
		t.Fatal("tên sai phải bị từ chối")
	}
	if _, err := reg.Create("nope", "a"); err == nil {
		t.Fatal("connector lạ phải bị từ chối")
	}
	a, err := reg.Create("dummy", "a")
	if err != nil || a.Name != "dummy-a" {
		t.Fatalf("phải tạo dummy-a: %v %v", a, err)
	}
	if _, err := reg.Create("dummy", "dummy-a"); err == nil {
		t.Fatal("trùng tên phải bị từ chối")
	}
	// khởi động lại: tài khoản được nạp từ Store
	reg2, _ := NewRegistry(store, l, []plug.Connector{dummy{}})
	if reg2.Get("dummy-a") == nil {
		t.Fatal("phải nạp lại tài khoản đã lưu")
	}
	if err := reg2.Remove("dummy-a"); err != nil || reg2.Get("dummy-a") != nil {
		t.Fatalf("phải xóa được: %v", err)
	}
	if left, _ := store.List(); len(left) != 0 {
		t.Fatalf("Store phải sạch sau khi xóa: %v", left)
	}
}

func TestToInt(t *testing.T) {
	if toInt(200) != 200 || toInt(float64(403)) != 403 || toInt("x") != 0 {
		t.Fatal("toInt sai")
	}
}
