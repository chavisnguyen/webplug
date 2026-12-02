// Package plug là interface duy nhất mà một connector cần biết.
// Connector không đụng tới trình duyệt, đăng nhập hay giới hạn tốc độ: webplug lo hết, connector chỉ khai báo
// "trang nào, đăng nhập chưa" và cung cấp các tool MCP, gọi web qua Session.
package plug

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

// Session là một tài khoản đã đăng nhập; mọi lời gọi chạy TRONG trang của trình duyệt thật.
// Không retry. Cầu dao nhảy hoặc quá tốc độ thì trả lỗi.
type Session interface {
	Eval(expr string) (any, error)    // biểu thức JS (có thể async), trả giá trị
	Fetch(FetchReq) (FetchRes, error) // fetch từ trong trang, mang cookie của phiên
}

type Tool struct {
	Name        string                                    `json:"name"`
	Description string                                    `json:"description"`
	InputSchema map[string]any                            `json:"inputSchema"`
	Handler     func(args map[string]any) (string, error) `json:"-"`
}

type Connector interface {
	ID() string             // "slack"; cũng là tiền tố tên tài khoản: slack-mm
	Name() string           // "Slack", hiện trên trang web
	StartURL() string       // trang mở ra khi đăng nhập
	LoggedInJS() string     // biểu thức JS, đúng khi đã đăng nhập
	TripBody() []string     // chuỗi trong response nghĩa là phiên chết (vd "invalid_auth") → cầu dao nhảy
	Tools(s Session) []Tool // gọi một lần cho mỗi tài khoản
}
