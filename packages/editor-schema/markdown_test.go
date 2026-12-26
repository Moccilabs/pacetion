package editorschema

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func inMarkdown(t *testing.T, blocks string) string {
	t.Helper()
	var decoded []any
	if err := json.Unmarshal([]byte(blocks), &decoded); err != nil {
		t.Fatal(err)
	}
	return Markdown(decoded, Names{
		Person: func(uuid.UUID) string { return "Mei Kurniawan" },
		Item:   func(uuid.UUID) string { return "WEB-41 Onboarding empty_state" },
		File: func(id uuid.UUID) string {
			if id == uuid.Nil {
				return ""
			}
			return "../files/a b.png"
		},
	})
}

// E10-REQ-14.
func TestMarkdown(t *testing.T) {
	t.Parallel()
	text := func(words, styles string) string {
		value, _ := json.Marshal(words)
		return `{"type":"text","text":` + string(value) + `,"styles":{` + styles + `}}`
	}
	block := func(kind, props, content string, children ...string) string {
		return `{"id":"b","type":"` + kind + `","props":{` + props + `},"content":[` + content + `],"children":[` + strings.Join(children, ",") + `]}`
	}
	cell := func(content, spans string) string {
		return `{"type":"tableCell","content":[` + content + `],"props":{` + spans + `}}`
	}
	for name, tc := range map[string]struct{ blocks, want string }{
		"nothing":            {block("paragraph", "", ""), ""},
		"a heading":          {block("heading", `"level":2`, text("Say what\nhappened", "")), "## Say what happened\n"},
		"styles":             {block("paragraph", "", text("Very ", `"bold":true`)+","+text("good", `"italic":true,"strike":true`)+","+text(" `a`", `"code":true`)), "**Very** *~~good~~* `` `a` ``\n"},
		"signs in the text":  {block("paragraph", "", text("# 1 * 2 <b> [x]", "")) + "," + block("paragraph", "", text("1. no list\n- none", "")), "\\# 1 \\* 2 \\<b\\> \\[x\\]\n\n1\\. no list\\\n\\- none\n"},
		"entities":           {block("paragraph", "", text("&lt;div&gt; &#60; R&D & more, a &", "")+","+text("amp;", "")), "\\&lt;div\\&gt; \\&#60; R&D & more, a \\&amp;\n"},
		"a link":             {block("paragraph", "", `{"type":"link","href":"https://example.com/a_(b)","content":[`+text("Docs", "")+`]}`), "[Docs](<https://example.com/a_(b)>)\n"},
		"a list in a list":   {block("numberedListItem", `"start":9`, text("one", "")) + "," + block("numberedListItem", "", text("two", ""), block("bulletListItem", "", text("a", "")), block("checkListItem", `"checked":true`, text("b", ""))) + "," + block("paragraph", "", text("after", "")), "9. one\n10. two\n    - a\n\n    - [x] b\n\nafter\n"},
		"code":               {block("codeBlock", `"language":"go"`, text("a := `x`\n```", "")), "````go\na := `x`\n```\n````\n"},
		"a callout":          {block("callout", "", text("Rule", `"bold":true`)+","+text("\nShort.", ""), block("paragraph", "", text("More", ""))), "> **Rule**\\\n> Short.\n>\n> More\n"},
		"a person, an item":  {block("paragraph", "", text("Ask ", "")+`,{"type":"mention","props":{"id":"x","user":"y"}},`+text(" about ", "")+`,{"type":"workItem","props":{"item":"z"}}`), "Ask @Mei Kurniawan about WEB-41 Onboarding empty\\_state\n"},
		"an image":           {block("image", `"file":"0199c1f0-0000-7000-8000-000000000004","name":"a[b].png"`, ""), "![a\\[b\\].png](<../files/a b.png>)\n"},
		"an image that left": {block("image", `"file":"","name":"old.png"`, ""), "old.png\n"},
		"a kind of tomorrow": {block("toggle", "", text("Still here", "")), "Still here\n"},
		"a table": {`{"id":"t","type":"table","props":{},"content":{"type":"tableContent","headerRows":1,"rows":[
			{"cells":[` + cell(text("State", ""), `"colspan":2,"rowspan":1`) + `,` + cell(text("a|b", ""), "") + `]},
			{"cells":[` + cell(text("x\ny", ""), `"rowspan":2,"colspan":1`) + `,` + cell(text("1", ""), "") + `,` + cell("", "") + `]},
			{"cells":[` + cell(text("2", ""), "") + `]}]},"children":[]}`, "| State |  | a\\|b |\n| --- | --- | --- |\n| x<br>y | 1 |  |\n|  | 2 |  |\n"},
		"a table without heading": {`{"id":"t","type":"table","props":{},"content":{"type":"tableContent","rows":[{"cells":[` + cell(text("a", ""), "") + `]}]},"children":[]}`, "|  |\n| --- |\n| a |\n"},
	} {
		if got := inMarkdown(t, "["+tc.blocks+"]"); got != tc.want {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, tc.want)
		}
	}
}

// Every kind of block that the editor has leaves its words in the Markdown.
func TestMarkdownOfEverything(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"everything", "embeds", "table", "links"} {
		source, err := os.ReadFile("samples/accepted/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		got := strings.ReplaceAll(inMarkdown(t, string(source)), `\`, "")
		var walk func(value any)
		walk = func(value any) {
			switch value := value.(type) {
			case []any:
				for _, one := range value {
					walk(one)
				}
			case map[string]any:
				if words, ok := value["text"].(string); ok {
					for word := range strings.FieldsSeq(strings.ReplaceAll(words, `\`, "")) {
						if !strings.Contains(got, word) {
							t.Errorf("%s: %q is not in\n%s", name, word, got)
						}
					}
				}
				for _, one := range value {
					walk(one)
				}
			}
		}
		var blocks any
		if err := json.Unmarshal(source, &blocks); err != nil {
			t.Fatal(err)
		}
		walk(blocks)
	}
}
