package slack

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// This file reproduces how the older slack-mcp-server turns a Slack message into one line of text, so that files
// written by existing scripts do not change just because the server did. The behaviour (including its quirks) is
// copied from that project's pkg/text/text_processor.go and the message conversion in pkg/handler/conversations.go.

// message is the part of a Slack message the text depends on.
type message struct {
	User        string       `json:"user"`
	Username    string       `json:"username"`
	Subtype     string       `json:"subtype"`
	Ts          string       `json:"ts"`
	ThreadTs    string       `json:"thread_ts"`
	Text        string       `json:"text"`
	Blocks      []block      `json:"blocks"`
	Attachments []attachment `json:"attachments"`
	Reactions   []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"reactions"`
}

// keep reports whether the old server returned this kind of message: normal messages, bot messages and thread
// broadcasts. Activity such as channel joins and topic changes is dropped.
func (m message) keep() bool {
	return m.Subtype == "" || m.Subtype == "bot_message" || m.Subtype == "thread_broadcast"
}

type block struct {
	Type   string          `json:"type"`
	Text   json.RawMessage `json:"text"` // an object for header/section blocks
	Fields []struct {
		Text string `json:"text"`
	} `json:"fields"`
	Elements []rich `json:"elements"`
}

// rich is an element of a rich_text or context block. Its text is a plain string.
type rich struct {
	Type     string          `json:"type"`
	Text     json.RawMessage `json:"text"`
	URL      string          `json:"url"`
	Range    string          `json:"range"`
	Elements []rich          `json:"elements"`
}

type attachment struct {
	Title      string `json:"title"`
	TitleLink  string `json:"title_link"`
	AuthorName string `json:"author_name"`
	Pretext    string `json:"pretext"`
	Text       string `json:"text"`
	Fields     []struct {
		Title string `json:"title"`
		Value string `json:"value"`
	} `json:"fields"`
	Footer string          `json:"footer"`
	Ts     json.RawMessage `json:"ts"`
	Blocks []block         `json:"blocks"`
}

// messageText is the single text field of a message: its text (or, if empty, its blocks), then its attachments.
func messageText(m message) string {
	text := m.Text
	if text == "" {
		text = blocksToText(m.Blocks)
	}
	text += attachmentsSuffix(text, m.Attachments)
	return processText(text)
}

// textOf reads a text that is either a JSON string or an object with a "text" field.
func textOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &o)
	return o.Text
}

func blocksToText(blocks []block) string {
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "header":
			if t := textOf(b.Text); t != "" {
				parts = append(parts, t)
			}
		case "section":
			if t := textOf(b.Text); t != "" {
				parts = append(parts, t)
			}
			for _, f := range b.Fields {
				if f.Text != "" {
					parts = append(parts, f.Text)
				}
			}
		case "rich_text":
			var sub []string
			for _, e := range b.Elements {
				if t := richElementText(e); t != "" {
					sub = append(sub, t)
				}
			}
			if t := strings.Join(sub, " "); t != "" {
				parts = append(parts, t)
			}
		case "context":
			for _, e := range b.Elements {
				if e.Type == "mrkdwn" || e.Type == "plain_text" {
					if t := textOf(e.Text); t != "" {
						parts = append(parts, t)
					}
				}
			}
		}
	}
	return strings.Join(parts, " ")
}

func richElementText(e rich) string {
	switch e.Type {
	case "rich_text_section", "rich_text_quote", "rich_text_preformatted":
		return richSectionText(e)
	case "rich_text_list":
		var parts []string
		for _, sub := range e.Elements {
			if t := richElementText(sub); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func richSectionText(e rich) string {
	var parts []string
	for _, el := range e.Elements {
		switch el.Type {
		case "text":
			if t := textOf(el.Text); t != "" {
				parts = append(parts, t)
			}
		case "link":
			if t := textOf(el.Text); t != "" {
				parts = append(parts, t)
			} else if el.URL != "" {
				parts = append(parts, el.URL)
			}
		case "broadcast":
			if el.Range != "" {
				parts = append(parts, "@"+el.Range)
			}
		}
	}
	return strings.Join(parts, "")
}

// attachmentsSuffix appends attachments after the message text. Quirk kept on purpose: when there is any
// attachment the ". " separator is added even if every attachment turns out empty.
func attachmentsSuffix(msgText string, atts []attachment) string {
	if len(atts) == 0 {
		return ""
	}
	var descriptions []string
	for _, a := range atts {
		if t := attachmentText(a); t != "" {
			descriptions = append(descriptions, t)
		}
	}
	prefix := ""
	if msgText != "" {
		prefix = ". "
	}
	return prefix + strings.Join(descriptions, ", ")
}

func attachmentText(a attachment) string {
	var parts []string
	if a.Title != "" {
		if a.TitleLink != "" {
			parts = append(parts, fmt.Sprintf("Title: [%s](%s)", a.Title, a.TitleLink))
		} else {
			parts = append(parts, "Title: "+a.Title)
		}
	}
	if a.AuthorName != "" {
		parts = append(parts, "Author: "+a.AuthorName)
	}
	if a.Pretext != "" {
		parts = append(parts, "Pretext: "+a.Pretext)
	}
	if a.Text != "" {
		parts = append(parts, "Text: "+a.Text)
	}
	for _, f := range a.Fields {
		switch {
		case f.Title != "" && f.Value != "":
			parts = append(parts, f.Title+": "+f.Value)
		case f.Title != "":
			parts = append(parts, f.Title)
		case f.Value != "":
			parts = append(parts, f.Value)
		}
	}
	if a.Footer != "" {
		ts, _ := isoFromSlackTs(strings.Trim(string(a.Ts), `"`) + ".000000")
		parts = append(parts, fmt.Sprintf("Footer: %s @ %s", a.Footer, ts))
	}
	if t := blocksToText(a.Blocks); t != "" {
		parts = append(parts, "Blocks: "+t)
	}
	r := strings.Join(parts, "; ")
	r = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(r)
	return strings.TrimSpace(r)
}

// isoFromSlackTs converts "1700000000.123456" to RFC 3339 UTC; anything else is an error (and empty text).
func isoFromSlackTs(ts string) (string, error) {
	p := strings.Split(ts, ".")
	if len(p) != 2 {
		return "", fmt.Errorf("invalid slack timestamp format: %s", ts)
	}
	sec, err := strconv.ParseInt(p[0], 10, 64)
	if err != nil {
		return "", err
	}
	micro, err := strconv.ParseInt(p[1], 10, 64)
	if err != nil {
		return "", err
	}
	return time.Unix(sec, micro*1000).UTC().Format(time.RFC3339), nil
}

func processText(s string) string {
	s = normalizeLinks(s)
	s = stripUnsafeRunes(s)
	s = inlineSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

var (
	slackLink    = regexp.MustCompile(`<(https?://[^>|]+)\|([^>]+)>`)
	markdownLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)]+)\)`)
	htmlLink     = regexp.MustCompile(`<a\s+href=["']([^"']+)["'][^>]*>([^<]+)</a>`)
	inlineSpace  = regexp.MustCompile(`[ \t]+`)
)

// normalizeLinks turns labelled links into "url - label", with a trailing comma unless the link ends the text.
// Bare <url> links, mentions (<@U1>), channels (<#C1>) and mailto links are left as Slack sends them.
func normalizeLinks(text string) string {
	isLast := func(original, current string) bool {
		pos := strings.LastIndex(current, original)
		return pos != -1 && strings.TrimSpace(current[pos+len(original):]) == ""
	}
	render := func(url, label string, last bool) string {
		out := url + " - " + label
		if !last {
			out += ","
		}
		return out
	}
	for _, m := range slackLink.FindAllStringSubmatch(text, -1) {
		text = strings.Replace(text, m[0], render(m[1], m[2], isLast(m[0], text)), 1)
	}
	for _, m := range markdownLink.FindAllStringSubmatch(text, -1) {
		text = strings.Replace(text, m[0], render(m[2], m[1], isLast(m[0], text)), 1)
	}
	for _, m := range htmlLink.FindAllStringSubmatch(text, -1) {
		text = strings.Replace(text, m[0], render(m[1], m[2], isLast(m[0], text)), 1)
	}
	return text
}

// stripUnsafeRunes drops control characters (except tab, newline, carriage return), DEL, BOM, zero-width
// space, direction marks and bidi overrides/isolates. ZWNJ and ZWJ are kept (needed for emoji and some scripts).
func stripUnsafeRunes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7F:
		case r >= 0x80 && r <= 0x9F:
		case r == 0xFEFF, r == 0x200B, r == 0x200E, r == 0x200F:
		case r >= 0x202A && r <= 0x202E:
		case r >= 0x2066 && r <= 0x2069:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
