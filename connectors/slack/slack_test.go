package slack

import (
	"encoding/csv"
	"strings"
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
	s := &Slack{ses: &fake{}, gap: time.Millisecond, users: map[string]user{"U1": {"alice", "Alice A"}}}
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
