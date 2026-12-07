package slack

import (
	"encoding/csv"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chavisnguyen/webplug/plug"
)

// Fake Session: returns canned data and never touches the real Slack.
type fake struct{ calls int }

func (f *fake) Eval(string) (any, error) { return "xoxc-fake", nil }
func (f *fake) Fetch(plug.FetchReq) (plug.FetchRes, error) {
	f.calls++
	return plug.FetchRes{Status: 200, Body: `{"ok":true,"messages":[` +
		`{"user":"U1","ts":"1796184026.921919","text":"hi, \"x\"","reactions":[{"name":"pray","count":1}]},` +
		`{"user":"U1","ts":"1796184000.000100","text":"old"}],"response_metadata":{"next_cursor":"CUR"}}`}, nil
}

func TestHistoryCompat(t *testing.T) {
	s := &Slack{ses: &fake{}, gap: time.Millisecond, sem: make(chan struct{}, 4), users: map[string]user{"U1": {"alice", "Alice A"}}}
	tools := s.buildTools()
	if len(tools) != 3 {
		t.Fatalf("want 3 tools, got %d", len(tools))
	}
	out, err := tools[0].Handler(map[string]any{"channel_id": "C1", "limit": float64(2)})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("want header + 2 rows, got %v %v", rows, err)
	}
	if strings.Join(rows[0], ",") != strings.Join(msgCols, ",") {
		t.Fatalf("columns differ: %v", rows[0])
	}
	if rows[1][0] != "1796184026.921919" || rows[1][2] != "alice" || rows[1][8] != "pray:1" || rows[1][7] != "2026-12-02T04:00:26Z" {
		t.Fatalf("row 1 is wrong: %v", rows[1])
	}
	if rows[1][9] != "" || rows[2][9] != "CUR" { // Cursor only on the last row
		t.Fatalf("Cursor must be on the last row: %q %q", rows[1][9], rows[2][9])
	}
}

func TestProcessTextMatchesOldServer(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"labelled link in the middle gets a comma", "see <https://x.test/pr/1|x.test/pr/1> now", "see https://x.test/pr/1 - x.test/pr/1, now"},
		{"labelled link at the end has no comma", "open <https://x.test/a|A>", "open https://x.test/a - A"},
		{"markdown link", "see [A](https://x.test/a) now", "see https://x.test/a - A, now"},
		{"bare link, mention, channel and mailto are untouched", "hi <@U123> <#C456> <https://x.test/a> <mailto:a@b.c|a@b.c>", "hi <@U123> <#C456> <https://x.test/a> <mailto:a@b.c|a@b.c>"},
		{"trim and collapse spaces", "  pushed \t  now \n\n", "pushed now"},
		{"control and zero-width characters are removed", "a\u200bb\x01c\u202ed", "abcd"},
	}
	for _, c := range cases {
		if got := processText(c.in); got != c.want {
			t.Errorf("%s: processText(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func decode(t *testing.T, js string) message {
	t.Helper()
	var m message
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMessageTextBlocksAndAttachments(t *testing.T) {
	// no text: the blocks are used (links by their label, mentions skipped)
	m := decode(t, `{"text":"","blocks":[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[
		{"type":"text","text":"Deploy "},{"type":"link","url":"https://x.test/d","text":"build 12"},{"type":"user","user_id":"U1"},{"type":"broadcast","range":"here"}]}]}]}`)
	if got, want := messageText(m), "Deploy build 12@here"; got != want {
		t.Errorf("blocks: got %q, want %q", got, want)
	}
	// a section block and a header
	m = decode(t, `{"text":"","blocks":[{"type":"header","text":{"type":"plain_text","text":"Alert"}},{"type":"section","text":{"type":"mrkdwn","text":"disk full"},"fields":[{"type":"mrkdwn","text":"host: a1"}]}]}`)
	if got, want := messageText(m), "Alert disk full host: a1"; got != want {
		t.Errorf("section: got %q, want %q", got, want)
	}
	// text plus an attachment: ". " then the attachment pieces joined with "; ", its blocks under "Blocks:"
	m = decode(t, `{"text":"please work on this ticket","attachments":[{"title":"CUR-1","title_link":"https://j.test/CUR-1","text":"fix it\nnow","footer":"Jira","ts":1700000000,
		"blocks":[{"type":"section","text":{"type":"mrkdwn","text":"*status*"}}]}]}`)
	// the title is built as a markdown link, which the link step then rewrites as "url - label," (odd, but what
	// the older server produced, e.g. "https://.../CUR-31269 - [VISA] Enhancement ...")
	want := "please work on this ticket. Title: https://j.test/CUR-1 - CUR-1,; Text: fix it now; Footer: Jira @ 2023-11-14T22:13:20Z; Blocks: *status*"
	if got := messageText(m); got != want {
		t.Errorf("attachment:\n got %q\nwant %q", got, want)
	}
	// quirk kept: an attachment that produces nothing still adds the separator, which is then trimmed away
	m = decode(t, `{"text":"hello","attachments":[{}]}`)
	if got := messageText(m); got != "hello." {
		t.Errorf("empty attachment: got %q, want %q", got, "hello.")
	}
}

func TestOnlyMessagesTheOldServerReturned(t *testing.T) {
	for st, want := range map[string]bool{"": true, "bot_message": true, "thread_broadcast": true, "channel_join": false, "channel_topic": false, "pinned_item": false} {
		if got := decode(t, `{"subtype":"`+st+`"}`).keep(); got != want {
			t.Errorf("subtype %q: keep=%v, want %v", st, got, want)
		}
	}
}

// At most SLACK_CONCURRENCY calls are in flight at once, yet they do overlap (the whole point of parallel calls).
type slowSession struct {
	mu          sync.Mutex
	now, maxNow int
}

func (f *slowSession) Eval(string) (any, error) { return "xoxc-fake", nil }
func (f *slowSession) Fetch(plug.FetchReq) (plug.FetchRes, error) {
	f.mu.Lock()
	f.now++
	if f.now > f.maxNow {
		f.maxNow = f.now
	}
	f.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	f.mu.Lock()
	f.now--
	f.mu.Unlock()
	return plug.FetchRes{Status: 200, Body: `{"ok":true}`}, nil
}

func TestCallsOverlapUpToTheConcurrencyLimit(t *testing.T) {
	ses := &slowSession{}
	s := &Slack{ses: ses, gap: time.Millisecond, sem: make(chan struct{}, 3), users: map[string]user{}}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.api("conversations.history", url.Values{}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if ses.maxNow != 3 {
		t.Fatalf("with a limit of 3, the highest number in flight at once should be 3, got %d", ses.maxNow)
	}
}

type rotatingTokenSession struct {
	tok     string
	status  int
	body    string
	evalCnt int
}

func (r *rotatingTokenSession) Eval(string) (any, error) {
	r.evalCnt++
	return r.tok, nil
}
func (r *rotatingTokenSession) Fetch(plug.FetchReq) (plug.FetchRes, error) {
	return plug.FetchRes{Status: r.status, Body: r.body}, nil
}

func TestTokenRefreshesAfterAPIError(t *testing.T) {
	ses := &rotatingTokenSession{tok: "xoxc-old", status: 200, body: `{"ok":false,"error":"invalid_auth"}`}
	s := &Slack{ses: ses, gap: time.Millisecond, sem: make(chan struct{}, 2), users: map[string]user{}}
	if _, err := s.api("users.info", url.Values{"user": {"U1"}}); err == nil {
		t.Fatal("expected error on invalid_auth")
	}
	ses.tok = "xoxc-new"
	ses.body = `{"ok":true}`
	if _, err := s.api("users.info", url.Values{"user": {"U1"}}); err != nil {
		t.Fatalf("expected refreshed token call to succeed: %v", err)
	}
	if ses.evalCnt != 2 {
		t.Fatalf("expected token Eval to re-run after auth error, evalCnt=%d", ses.evalCnt)
	}
}

// A message that merely mentions an auth error must not trip the breaker; the real error must.
func TestTripBodyIgnoresMessageText(t *testing.T) {
	msg, _ := json.Marshal(map[string]any{"ok": true, "messages": []map[string]string{{"text": `got "error":"invalid_auth" again, invalid_auth`}}})
	dead := `{"ok":false,"error":"invalid_auth"}`
	hit := func(body string) bool {
		for _, s := range New().TripBody() {
			if strings.Contains(body, s) {
				return true
			}
		}
		return false
	}
	if hit(string(msg)) {
		t.Fatalf("message text tripped the breaker: %s", msg)
	}
	if !hit(dead) {
		t.Fatal("a real invalid_auth response must trip the breaker")
	}
}
