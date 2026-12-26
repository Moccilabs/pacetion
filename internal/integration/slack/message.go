package slack

import (
	"encoding/json"
	"net/url"
	"strings"
)

// maxText is what a message shows of one line. Slack refuses very long ones.
const maxText = 500

// Message is what a direct message says. None of it is formatted, whatever signs are in it.
type Message struct {
	Lead   string // who did what
	Item   string // what it is about, which leads to URL
	URL    string
	Detail string // one more line, or empty
}

type element struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	URL      string    `json:"url,omitempty"`
	Elements []element `json:"elements,omitempty"`
}

// form returns the message for chat.postMessage. What people see are elements of rich text: Slack
// reads no formatting, mentions or links in their text, so a title like <!channel> or *a* is only a
// title. The same without the link is for notifications of the system, and for programs that cannot
// show the elements. Slack does read that one, so it is escaped, and its formatting is off.
func (m Message) form() (url.Values, error) {
	lead, item, detail := short(m.Lead), short(m.Item), short(m.Detail)
	line := []element{{Type: "text", Text: lead + "\n"}, {Type: "link", URL: m.URL, Text: item}}
	plain := lead + ": " + item
	if detail != "" {
		line = append(line, element{Type: "text", Text: "\n" + detail})
		plain += " (" + detail + ")"
	}
	blocks, err := json.Marshal([]element{{Type: "rich_text", Elements: []element{{Type: "rich_text_section", Elements: line}}}})
	if err != nil {
		return nil, err
	}
	return url.Values{
		"blocks": {string(blocks)}, "text": {escape(plain)}, "mrkdwn": {"false"}, "parse": {"none"}, "link_names": {"false"},
		"unfurl_links": {"false"}, "unfurl_media": {"false"},
	}, nil
}

// escape keeps Slack from reading mentions and links in a text.
var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

// short returns a text on one line, and only its beginning if it is very long.
func short(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxText {
		return string(runes[:maxText-1]) + "…"
	}
	return text
}
