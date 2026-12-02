// Package browser là lớp trừu tượng trình duyệt. Phần còn lại của webplug chỉ biết hai interface này,
// nên Camoufox có thể đổi sang trình duyệt khác, hoặc thay bằng bản giả khi test.
package browser

// Page là một trang đang mở trong một phiên trình duyệt.
type Page interface {
	Goto(url string) error
	Evaluate(expr string, arg ...any) (any, error)
	URL() string
	Screenshot() ([]byte, error)
	Closed() bool // người dùng tự đóng cửa sổ
	Close() error // đóng cả phiên (cookie vẫn nằm lại trong profileDir)
}

// Launcher mở một phiên có lưu trạng thái (cookie, localStorage) trong profileDir.
type Launcher interface {
	Launch(profileDir string, headless bool) (Page, error)
}
