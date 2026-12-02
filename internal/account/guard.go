package account

import (
	"fmt"
	"sync"
	"time"
)

// Error carries an HTTP status so the API layer can answer with the right code.
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func errf(code int, format string, a ...any) *Error { return &Error{code, fmt.Sprintf(format, a...)} }

// Guard protects one account: a rate limit and a circuit breaker.
// Once the breaker trips, every call is refused until the user resets it. There are no retries at any layer.
// ponytail: held in memory only; restarting webplug resets it. Persist to disk if that ever matters.
type Guard struct {
	mu      sync.Mutex
	rate    int
	hits    []time.Time
	tripped string
	last    time.Time
}

func NewGuard(ratePerMin int) *Guard { return &Guard{rate: ratePerMin} }

// Admit lets a call through or returns an error (409 breaker open, 429 over the rate). Admitted calls count toward the rate.
func (g *Guard) Admit() *Error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tripped != "" {
		return errf(409, "circuit breaker is open (%s): log in again or clear the warning in the web UI", g.tripped)
	}
	if len(g.recent()) >= g.rate {
		return errf(429, "over %d calls/minute", g.rate)
	}
	g.hits = append(g.hits, time.Now())
	g.last = time.Now()
	return nil
}

func (g *Guard) recent() []time.Time { // call with mu held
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
