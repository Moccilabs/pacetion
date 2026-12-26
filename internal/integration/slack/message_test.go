package slack

import (
	"encoding/json"
	"strings"
	"testing"
)

// E13-REQ-03: whatever is in a title, it is text, and calls nobody.
func TestTitlesAreOnlyText(t *testing.T) {
	t.Parallel()
	for title, escaped := range map[string]string{
		"<!channel>":              "&lt;!channel&gt;",
		"*a*":                     "*a*",
		"<@U123> & <https://x|y>": "&lt;@U123&gt; &amp; &lt;https://x|y&gt;",
		"&lt;!here&gt;":           "&amp;lt;!here&amp;gt;",
		"two\nlines `code`":       "two lines `code`",
	} {
		form, err := Message{Lead: "Maya assigned you", Item: "WEB-1 " + title, URL: "https://pacetion.example.com/acme/work-items/WEB-1"}.form()
		if err != nil {
			t.Fatal(err)
		}
		// This one is read by Slack, so it is escaped, and its formatting is off.
		if want := "Maya assigned you: WEB-1 " + escaped; form.Get("text") != want || form.Get("mrkdwn") != "false" || form.Get("parse") != "none" || form.Get("link_names") != "false" {
			t.Errorf("%q becomes %v, want the text %q", title, form, want)
		}
		if form.Get("unfurl_links") != "false" || form.Get("unfurl_media") != "false" {
			t.Errorf("links are unfurled: %v", form)
		}
		// These are elements, whose text Slack does not read. Only the types say what they are.
		var blocks []element
		if err := json.Unmarshal([]byte(form.Get("blocks")), &blocks); err != nil {
			t.Fatal(err)
		}
		if len(blocks) != 1 || blocks[0].Type != "rich_text" || len(blocks[0].Elements) != 1 {
			t.Fatalf("blocks %+v", blocks)
		}
		section := blocks[0].Elements[0]
		if section.Type != "rich_text_section" || len(section.Elements) != 2 || section.Elements[0].Type != "text" || section.Elements[0].Text != "Maya assigned you\n" {
			t.Fatalf("section %+v", section)
		}
		link := section.Elements[1]
		if link.Type != "link" || link.URL != "https://pacetion.example.com/acme/work-items/WEB-1" || link.Text != "WEB-1 "+strings.ReplaceAll(title, "\n", " ") {
			t.Errorf("link %+v", link)
		}
	}
}

func TestLongTitlesAreCut(t *testing.T) {
	t.Parallel()
	if got := short(strings.Repeat("ä", 600)); len([]rune(got)) != maxText || !strings.HasSuffix(got, "ä…") {
		t.Errorf("%d signs", len([]rune(got)))
	}
}
