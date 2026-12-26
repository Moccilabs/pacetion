package editorschema

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Names say what the IDs in a text mean to whoever reads the Markdown.
type Names struct {
	Person func(id uuid.UUID) string
	Item   func(id uuid.UUID) string
	// File returns where an image is, or "" when it is gone.
	File func(id uuid.UUID) string
}

// Markdown writes blocks as GitHub Flavored Markdown. A kind that it does not know becomes its
// text, so that no words are lost. It takes decoded JSON.
func Markdown(blocks []any, names Names) string {
	lines := markdown{names}.blocks(blocks)
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

type markdown struct{ names Names }

// lists are the kinds whose blocks stand under each other without an empty line.
var lists = map[string]bool{"bulletListItem": true, "numberedListItem": true, "checkListItem": true}

func (m markdown) blocks(blocks []any) (lines []string) {
	before, number := "", 0
	for _, one := range blocks {
		block, _ := one.(map[string]any)
		kind, _ := block["type"].(string)
		props, _ := block["props"].(map[string]any)
		if kind != "numberedListItem" {
			number = 0
		} else if start, ok := integer(props["start"]); ok && number == 0 {
			number = start
		} else {
			number++
		}
		written := m.block(kind, props, block, number)
		if len(written) == 0 {
			continue // an empty paragraph is only there for the look
		}
		if len(lines) > 0 && (kind != before || !lists[kind]) {
			lines = append(lines, "")
		}
		lines, before = append(lines, written...), kind
	}
	return lines
}

func (m markdown) block(kind string, props, block map[string]any, number int) []string {
	children, _ := block["children"].([]any)
	text := m.inline(block["content"])
	inside := func(first, rest string) []string {
		lines := strings.Split(atStart(text), "\n")
		return prefixed(append(lines, m.blocks(children)...), first, rest)
	}
	switch kind {
	case "bulletListItem":
		return inside("- ", "  ")
	case "numberedListItem":
		marker := fmt.Sprintf("%d. ", number)
		return inside(marker, strings.Repeat(" ", len(marker)))
	case "checkListItem":
		if props["checked"] == true {
			return inside("- [x] ", "  ")
		}
		return inside("- [ ] ", "  ")
	case "quote", "callout":
		lines := strings.Split(atStart(text), "\n")
		if more := m.blocks(children); len(more) > 0 {
			lines = append(append(lines, ""), more...)
		}
		return prefixed(lines, "> ", "> ")
	}
	var lines []string
	switch kind {
	case "heading":
		level, _ := integer(props["level"])
		if text != "" {
			lines = []string{strings.Repeat("#", min(max(level, 1), 6)) + " " + strings.ReplaceAll(text, "\\\n", " ")}
		}
	case "codeBlock":
		language, _ := props["language"].(string)
		code := plain(block["content"])
		fence := strings.Repeat("`", max(3, longestRun(code)+1))
		lines = append(append([]string{fence + language}, strings.Split(code, "\n")...), fence)
	case "table":
		lines = m.table(block["content"])
	case "image":
		name, _ := props["name"].(string)
		file, _ := props["file"].(string)
		id, _ := uuid.Parse(file)
		if path := m.names.File(id); path != "" {
			lines = []string{"![" + escape(name) + "](<" + strings.NewReplacer("<", "%3C", ">", "%3E", "\n", "%0A").Replace(path) + ">)"}
		} else if name != "" {
			lines = []string{escape(name)}
		}
	default:
		if text != "" {
			lines = strings.Split(atStart(text), "\n")
		}
	}
	if more := m.blocks(children); len(more) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, more...)
	}
	return lines
}

func prefixed(lines []string, first, rest string) []string {
	for n, line := range lines {
		prefix := rest
		if n == 0 {
			prefix = first
		}
		lines[n] = strings.TrimRight(prefix+line, " ")
	}
	return lines
}

func (m markdown) inline(content any) string {
	var text strings.Builder
	parts, _ := content.([]any)
	for _, one := range parts {
		part, _ := one.(map[string]any)
		props, _ := part["props"].(map[string]any)
		switch part["type"] {
		case "link":
			href, _ := part["href"].(string)
			fmt.Fprintf(&text, "[%s](<%s>)", m.inline(part["content"]), strings.NewReplacer("<", "%3C", ">", "%3E", `\`, "%5C").Replace(href))
		case "mention":
			user, _ := props["user"].(string)
			id, _ := uuid.Parse(user)
			text.WriteString(escape("@" + m.names.Person(id)))
		case "workItem":
			item, _ := props["item"].(string)
			id, _ := uuid.Parse(item)
			text.WriteString(escape(m.names.Item(id)))
		default:
			words, _ := part["text"].(string)
			styles, _ := part["styles"].(map[string]any)
			text.WriteString(styled(words, styles))
		}
	}
	return text.String()
}

func styled(text string, styles map[string]any) string {
	// A marker next to a space is no marker, so the spaces go outside.
	core := strings.TrimSpace(text)
	if core == "" {
		return strings.ReplaceAll(text, "\n", "\\\n")
	}
	before, after, _ := strings.Cut(text, core)
	if styles["code"] == true {
		fence := strings.Repeat("`", longestRun(core)+1)
		if strings.HasPrefix(core, "`") || strings.HasSuffix(core, "`") {
			core = " " + core + " "
		}
		core = fence + strings.ReplaceAll(core, "\n", " ") + fence
	} else {
		core = strings.ReplaceAll(escape(core), "\n", "\\\n")
	}
	for _, style := range []struct{ name, open, end string }{{"strike", "~~", "~~"}, {"italic", "*", "*"}, {"bold", "**", "**"}, {"underline", "<u>", "</u>"}} {
		if styles[style.name] == true {
			core = style.open + core + style.end
		}
	}
	return strings.ReplaceAll(before, "\n", "\\\n") + core + strings.ReplaceAll(after, "\n", "\\\n")
}

// table writes a grid, because Markdown has no cells over several rows or columns: what they cover
// stays empty. The first line always is a heading there, so without one it is empty too.
func (m markdown) table(content any) (lines []string) {
	table, _ := content.(map[string]any)
	rows, _ := table["rows"].([]any)
	grid := make([][]string, len(rows))
	taken := map[[2]int]bool{}
	width := 0
	for r, one := range rows {
		row, _ := one.(map[string]any)
		cells, _ := row["cells"].([]any)
		column := 0
		for _, one := range cells {
			cell, _ := one.(map[string]any)
			props, _ := cell["props"].(map[string]any)
			for taken[[2]int{r, column}] {
				column++
			}
			columns, _ := integer(props["colspan"])
			down, _ := integer(props["rowspan"])
			for y := r; y < min(r+max(down, 1), len(rows)); y++ {
				for x := column; x < column+max(columns, 1); x++ {
					taken[[2]int{y, x}] = true
				}
			}
			for len(grid[r]) < column {
				grid[r] = append(grid[r], "")
			}
			text := strings.NewReplacer("\\\n", "<br>", "|", `\|`).Replace(m.inline(cell["content"]))
			grid[r] = append(grid[r], text)
			column += max(columns, 1)
			width = max(width, column)
		}
	}
	if width == 0 {
		return nil
	}
	if header, _ := integer(table["headerRows"]); header == 0 {
		grid = slices.Insert(grid, 0, nil)
	}
	for r, row := range grid {
		row = append(row, make([]string, width-len(row))...)
		lines = append(lines, "| "+strings.Join(row, " | ")+" |")
		if r == 0 {
			lines = append(lines, "|"+strings.Repeat(" --- |", width))
		}
	}
	return lines
}

// plain is text without any markers, as code needs it.
func plain(content any) string {
	var text strings.Builder
	parts, _ := content.([]any)
	for _, one := range parts {
		part, _ := one.(map[string]any)
		words, _ := part["text"].(string)
		text.WriteString(words)
	}
	return text.String()
}

var special = regexp.MustCompile("[\\\\`*_\\[\\]<>~]")

// entity finds what a reader takes for one sign, such as &lt;, also when the rest of it could follow.
var entity = regexp.MustCompile(`&(#?[0-9A-Za-z]*(?:;|$))`)

func escape(text string) string {
	return entity.ReplaceAllString(special.ReplaceAllString(text, `\$0`), `\&$1`)
}

// begins finds what would turn a paragraph into a heading, a list or a line.
var begins = regexp.MustCompile(`(?m)^(\s*)([#+=-]|\d+[.)])`)

func atStart(text string) string {
	return begins.ReplaceAllStringFunc(text, func(found string) string {
		return found[:len(found)-1] + `\` + found[len(found)-1:]
	})
}

func longestRun(text string) (longest int) {
	run := 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

func integer(value any) (int, bool) {
	switch value := value.(type) {
	case json.Number:
		n, err := value.Int64()
		return int(n), err == nil
	case float64:
		return int(value), true
	}
	return 0, false
}
