package slack

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"github.com/chavisnguyen/webplug/plug"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Tool names and CSV columns match the older slack-mcp-server so existing scripts only need a new URL.

var msgCols = []string{"MsgID", "UserID", "UserName", "RealName", "Channel", "ThreadTs", "Text", "Time", "Reactions", "Cursor"}

func (s *Slack) buildTools() []plug.Tool {
	obj := func(props map[string]any, req ...string) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": req}
	}
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	return []plug.Tool{
		{
			Name:        "conversations_history",
			Description: "Messages of a channel or DM, newest first. Returns CSV; the Cursor column on the last row is for the next page.",
			InputSchema: obj(map[string]any{
				"channel_id": str("channel or DM ID, e.g. C0123 or D0123"),
				"limit":      str("max messages per page, default 50"),
				"cursor":     str("the Cursor column value from the previous page"),
				"oldest":     str("only messages after this ts (optional)"),
			}, "channel_id"),
			Handler: func(a map[string]any) (string, error) {
				f := url.Values{"channel": {arg(a, "channel_id")}, "limit": {limitOr(a, "50")}}
				copyArg(f, a, "cursor", "cursor")
				copyArg(f, a, "oldest", "oldest")
				return s.messages("conversations.history", f, arg(a, "channel_id"))
			},
		},
		{
			Name:        "conversations_replies",
			Description: "The messages of a thread (including the first one), oldest first. Returns CSV.",
			InputSchema: obj(map[string]any{
				"channel_id": str("channel or DM ID"),
				"thread_ts":  str("ts of the thread's first message"),
				"limit":      str("max messages per page, default 50"),
				"cursor":     str("the Cursor column value from the previous page"),
			}, "channel_id", "thread_ts"),
			Handler: func(a map[string]any) (string, error) {
				f := url.Values{"channel": {arg(a, "channel_id")}, "ts": {arg(a, "thread_ts")}, "limit": {limitOr(a, "50")}}
				copyArg(f, a, "cursor", "cursor")
				return s.messages("conversations.replies", f, arg(a, "channel_id"))
			},
		},
		{
			Name:        "channels_me",
			Description: "Your own conversations (DMs and group DMs by default). Returns CSV: ID, Name, Purpose, Cursor.",
			InputSchema: obj(map[string]any{
				"channel_types": str("comma-separated, e.g. im,mpim,public_channel,private_channel; default im,mpim"),
				"limit":         str("max rows per page, default 200"),
				"cursor":        str("the Cursor column value from the previous page"),
			}),
			Handler: func(a map[string]any) (string, error) {
				types := arg(a, "channel_types")
				if types == "" {
					types = "im,mpim"
				}
				f := url.Values{"types": {types}, "exclude_archived": {"true"}, "limit": {limitOr(a, "200")}}
				copyArg(f, a, "cursor", "cursor")
				return s.myChannels(f)
			},
		},
	}
}

func (s *Slack) messages(method string, f url.Values, channel string) (string, error) {
	b, err := s.api(method, f)
	if err != nil {
		return "", err
	}
	var r struct {
		Messages []struct {
			User      string `json:"user"`
			BotID     string `json:"bot_id"`
			Username  string `json:"username"`
			Ts        string `json:"ts"`
			ThreadTs  string `json:"thread_ts"`
			Text      string `json:"text"`
			Reactions []struct {
				Name  string `json:"name"`
				Count int    `json:"count"`
			} `json:"reactions"`
		} `json:"messages"`
		Meta struct {
			Next string `json:"next_cursor"`
		} `json:"response_metadata"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", err
	}
	rows := make([][]string, 0, len(r.Messages))
	for i, m := range r.Messages {
		u := s.userOf(m.User)
		if u.Name == "" {
			u.Name = m.Username // bot
		}
		var rx []string
		for _, x := range m.Reactions {
			rx = append(rx, fmt.Sprintf("%s:%d", x.Name, x.Count))
		}
		cur := ""
		if i == len(r.Messages)-1 {
			cur = r.Meta.Next
		}
		rows = append(rows, []string{m.Ts, m.User, u.Name, u.Real, channel, m.ThreadTs, m.Text, slackTime(m.Ts), strings.Join(rx, "|"), cur})
	}
	return toCSV(msgCols, rows), nil
}

func (s *Slack) myChannels(f url.Values) (string, error) {
	b, err := s.api("users.conversations", f)
	if err != nil {
		return "", err
	}
	var r struct {
		Channels []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			User   string `json:"user"`
			IsIM   bool   `json:"is_im"`
			IsMPIM bool   `json:"is_mpim"`
		} `json:"channels"`
		Meta struct {
			Next string `json:"next_cursor"`
		} `json:"response_metadata"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", err
	}
	rows := make([][]string, 0, len(r.Channels))
	for i, c := range r.Channels {
		name, purpose := "#"+c.Name, ""
		switch {
		case c.IsIM:
			u := s.userOf(c.User)
			name, purpose = "@"+u.Name, "DM with "+u.Real
		case c.IsMPIM:
			name, purpose = "@"+c.Name, "Group DM with "+strings.ReplaceAll(strings.TrimPrefix(c.Name, "mpdm-"), "--", ", ")
		}
		cur := ""
		if i == len(r.Channels)-1 {
			cur = r.Meta.Next
		}
		rows = append(rows, []string{c.ID, name, purpose, cur})
	}
	return toCSV([]string{"ID", "Name", "Purpose", "Cursor"}, rows), nil
}

func slackTime(ts string) string {
	sec, _, _ := strings.Cut(ts, ".")
	n, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return ""
	}
	return time.Unix(n, 0).UTC().Format("2006-01-02T15:04:05Z")
}

func toCSV(cols []string, rows [][]string) string {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Write(cols)
	w.WriteAll(rows)
	w.Flush()
	return buf.String()
}

// arg reads a string parameter; it also accepts numbers (JSON clients often send limit as a number).
func arg(a map[string]any, k string) string {
	switch v := a[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func limitOr(a map[string]any, def string) string {
	if v := arg(a, "limit"); v != "" {
		return v
	}
	return def
}

func copyArg(f url.Values, a map[string]any, from, to string) {
	if v := arg(a, from); v != "" {
		f.Set(to, v)
	}
}
