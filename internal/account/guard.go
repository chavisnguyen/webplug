package account

import (
	"fmt"
	"sync"
	"time"
)

// Error mang mã HTTP để lớp API trả đúng trạng thái.
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func errf(code int, format string, a ...any) *Error { return &Error{code, fmt.Sprintf(format, a...)} }

// Guard là bảo vệ của một tài khoản: giới hạn tốc độ và cầu dao.
// Cầu dao nhảy thì từ chối mọi lời gọi cho tới khi người dùng Reset. Không có retry ở bất kỳ tầng nào.
// ponytail: chỉ giữ trong bộ nhớ; restart webplug là reset, lưu xuống đĩa nếu cần.
type Guard struct {
	mu      sync.Mutex
	rate    int
	hits    []time.Time
	tripped string
	last    time.Time
}

func NewGuard(ratePerMin int) *Guard { return &Guard{rate: ratePerMin} }

// Admit cho qua hoặc trả lỗi (409 cầu dao, 429 quá tốc độ). Cho qua thì tính vào số lời gọi.
func (g *Guard) Admit() *Error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tripped != "" {
		return errf(409, "cầu dao đã nhảy (%s): đăng nhập lại hoặc bỏ cảnh báo trên trang quản lý", g.tripped)
	}
	if len(g.recent()) >= g.rate {
		return errf(429, "vượt %d lời gọi/phút", g.rate)
	}
	g.hits = append(g.hits, time.Now())
	g.last = time.Now()
	return nil
}

func (g *Guard) recent() []time.Time { // gọi khi đang giữ mu
	cut := time.Now().Add(-time.Minute)
	i := 0
	for i < len(g.hits) && g.hits[i].Before(cut) {
		i++
	}
	g.hits = g.hits[i:]
	return g.hits
}

func (g *Guard) Trip(reason string) { g.mu.Lock(); g.tripped = reason; g.mu.Unlock() }
func (g *Guard) Reset()             { g.mu.Lock(); g.tripped = ""; g.mu.Unlock() }

func (g *Guard) Tripped() string { g.mu.Lock(); defer g.mu.Unlock(); return g.tripped }
func (g *Guard) Recent() int     { g.mu.Lock(); defer g.mu.Unlock(); return len(g.recent()) }
func (g *Guard) LastUsed() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last
}
