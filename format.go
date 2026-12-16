package main

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Render published comments and story text. The live editor mirrors these
// rules in web/preview.js. Text always goes through literal(), including code
// and link labels. Only the renderer supplies tags, class names and attributes.
type formatter struct {
	out               *bytes.Buffer
	links, highlights int
}

func (f *formatter) literal(s string) {
	if strings.ContainsAny(s, "'\"&<>\x00") {
		template.HTMLEscape(f.out, []byte(s))
	} else {
		f.out.WriteString(s)
	}
}

const fence = "```"

// Four spaces still introduce code. A marker needs both a separator
// and some text, so a lone star, "-1" and "++i" stay literal.
var bullet = regexp.MustCompile(`^( {0,3})[-*+][ \t]+([^ \t].*)$`)

// Keep the article-only syntax out of comments. In particular, a year
// followed by a period in an old comment must not become a list.
var numbered = regexp.MustCompile(`^( {0,3})[0-9]{1,9}\.[ \t]+([^ \t].*)$`)

func listMarker(line string, story bool) (string, []string) {
	if len(line) > 0 && strings.IndexByte(" -*+", line[0]) >= 0 {
		if match := bullet.FindStringSubmatch(line); match != nil {
			return "ul", match
		}
	}
	if story {
		if match := numbered.FindStringSubmatch(line); match != nil {
			return "ol", match
		}
	}
	return "", nil
}

// An indented marker belongs to the preceding item. Only the outer list
// (parent == -1) can start a sublist, so recursion stops there.
func (f *formatter) list(lines []string, parent int, tag string, story bool) []string {
	f.out.WriteString("<" + tag + ">")
	for len(lines) > 0 {
		kind, match := listMarker(lines[0], story)
		if kind != tag || len(match[1]) <= parent {
			break
		}
		lines = lines[1:]
		f.out.WriteString("<li>")
		f.inline(match[2])
		if parent == -1 && len(lines) > 0 {
			if child, next := listMarker(lines[0], story); next != nil && len(next[1]) > len(match[1]) {
				lines = f.list(lines, len(match[1]), child, story)
			}
		}
		f.out.WriteString("</li>")
	}
	f.out.WriteString("</" + tag + ">")
	return lines
}

// Only unescaped pipes outside inline code separate cells. Keep this rule
// local to tables so backslashes in ordinary prose keep their meaning.
var tableToken = regexp.MustCompile("\\\\[\\\\`|]|`[^`]+`|\\|")
var tableDivider = regexp.MustCompile(`^:?-+:?$`)

// Require a pipe even for a single column so a story divider stays a divider.
func tableCells(line string) []string {
	if !strings.Contains(line, "|") || strings.HasPrefix(line, "    ") {
		return nil
	}
	line = strings.TrimSpace(line)
	var cells []string
	start := 0
	for _, span := range tableToken.FindAllStringIndex(line, -1) {
		if line[span[0]] != '|' {
			continue
		}
		if span[0] != 0 {
			cells = append(cells, strings.TrimSpace(line[start:span[0]]))
		}
		start = span[1]
	}
	if start != 0 && start < len(line) {
		cells = append(cells, strings.TrimSpace(line[start:]))
	}
	return cells
}

// Existing block markers take precedence in headers and data rows.
// The divider itself can start with a single dash followed by a space.
func tableRow(line string, story bool) []string {
	if strings.HasPrefix(line, fence) || strings.HasPrefix(line, ">") ||
		story && (strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ")) {
		return nil
	}
	if tag, _ := listMarker(line, story); tag != "" {
		return nil
	}
	return tableCells(line)
}

// Validate both lines before emitting markup. A different column count
// ends the table without discarding any text from the following line.
func (f *formatter) table(lines []string, story bool, blank bool) int {
	if len(lines) < 2 || !strings.Contains(lines[0], "|") || !strings.Contains(lines[1], "-") {
		return 0
	}
	align := tableCells(lines[1])
	if len(align) == 0 {
		return 0
	}
	for i, cell := range align {
		if !tableDivider.MatchString(cell) {
			return 0
		}
		switch {
		case !strings.HasSuffix(cell, ":"):
			align[i] = ""
		case strings.HasPrefix(cell, ":"):
			align[i] = "center"
		default:
			align[i] = "right"
		}
	}
	header := tableRow(lines[0], story)
	if len(header) != len(align) {
		return 0
	}

	row := func(tag string, cells []string) {
		f.out.WriteString("<tr>")
		for i, cell := range cells {
			f.out.WriteString("<" + tag)
			if align[i] != "" {
				f.out.WriteString(` class="` + align[i] + `"`)
			}
			f.out.WriteByte('>')
			f.inline(strings.ReplaceAll(cell, `\|`, "|"))
			f.out.WriteString("</" + tag + ">")
		}
		f.out.WriteString("</tr>")
	}
	if blank {
		f.out.WriteByte('\n')
	}
	f.out.WriteString(`<div class="table-scroll"><table><thead>`)
	row("th", header)
	f.out.WriteString("</thead><tbody>")
	n := 2
	for n < len(lines) {
		cells := tableRow(lines[n], story)
		if len(cells) != len(align) {
			break
		}
		row("td", cells)
		n++
	}
	f.out.WriteString("</tbody></table></div>")
	return n
}

func body(text string) template.HTML {
	var out bytes.Buffer
	writeBody(&out, text)
	return template.HTML(out.String())
}

func storyBody(text string) template.HTML {
	var out bytes.Buffer
	f := formatter{out: &out, links: 128, highlights: 2048}
	f.render(text, true)
	return template.HTML(out.String())
}

func writeBody(out *bytes.Buffer, text string) {
	f := formatter{out: out, links: 16, highlights: 128}
	f.render(text, false)
}

func (f *formatter) render(text string, story bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	plain, blank := false, false
	for len(lines) > 0 {
		line := lines[0]
		if n := f.table(lines, story, plain && blank); n > 0 {
			lines = lines[n:]
			plain = false
			continue
		}
		tag, _ := listMarker(line, story)
		quote := strings.HasPrefix(line, ">")
		// With pre-wrap the final newline ends the preceding line.
		// Finish an explicit empty line before a list or quote, too.
		if plain && blank && (tag != "" || quote) {
			f.out.WriteByte('\n')
		}
		if tag != "" {
			lines = f.list(lines, -1, tag, story)
			plain = false
			continue
		}
		lines = lines[1:]
		switch {
		case len(line) >= 2*len(fence) && strings.HasPrefix(line, fence) && strings.HasSuffix(line, fence):
			f.code(line[len(fence):len(line)-len(fence)], "")
		case strings.HasPrefix(line, fence):
			// A missing closing fence keeps the rest literal, including
			// unfinished code in a preview. Never echo the language as HTML.
			lang := strings.TrimSpace(line[len(fence):])
			n := 0
			for n < len(lines) && strings.TrimSpace(lines[n]) != fence {
				n++
			}
			f.code(strings.Join(lines[:n], "\n"), lang)
			lines = lines[min(n+1, len(lines)):]
		case strings.HasPrefix(line, "    "):
			code := []string{line[4:]}
			for len(lines) > 0 && strings.HasPrefix(lines[0], "    ") {
				code = append(code, lines[0][4:])
				lines = lines[1:]
			}
			f.code(strings.Join(code, "\n"), "")
		case story && (strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ")):
			tag, skip := "h2", 3
			if line[2] == '#' {
				tag, skip = "h3", 4
			}
			f.out.WriteString("<" + tag + ">")
			f.inline(strings.TrimSpace(line[skip:]))
			f.out.WriteString("</" + tag + ">")
		case story && line == "---":
			f.out.WriteString("<hr>")
		case quote:
			f.out.WriteString("<q>")
			f.inline(strings.TrimSpace(line[1:]))
			f.out.WriteString("</q>")
		default:
			if plain {
				f.out.WriteByte('\n')
			}
			f.inline(line)
			plain, blank = true, line == ""
			continue
		}
		plain = false
	}
}

// Consume a labelled link as one token, before looking for bare URLs or
// emphasis inside it. Allow a balanced pair of parentheses in a URL path.
const urlChar = "[^\\s\\p{Z}<>\"'`()]"

var inlineToken = regexp.MustCompile(
	"\\\\[\\\\*_+>`-]|" +
		"`[^`]+`|" +
		`\[[^\[\]]+\]\(https?://(?:` + urlChar + `|\(` + urlChar + `*\))+\)|` +
		"https?://[^\\s\\p{Z}<>\"'`]+|" +
		`\*+|_+`)

func word(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

var emphasisTags = map[string][2]string{
	"*":   {"<em>", "</em>"},
	"_":   {"<em>", "</em>"},
	"**":  {"<strong>", "</strong>"},
	"***": {"<em><strong>", "</strong></em>"},
}

// Match complete, same-line pairs of the same delimiter. Keep word-internal
// punctuation literal, including snake_case, __init__ and multiplication.
func emphasis(line string, tokens [][]int) []string {
	open := make(map[string]int)
	var tags []string
	for i, span := range tokens {
		start, end := span[0], span[1]
		marker := line[start:end]
		pair, ok := emphasisTags[marker]
		if !ok {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(line[:start])
		after, _ := utf8.DecodeRuneInString(line[end:])
		if j, found := open[marker]; found && !unicode.IsSpace(before) && !word(after) {
			if tags == nil {
				tags = make([]string, len(tokens))
			}
			tags[j], tags[i] = pair[0], pair[1]
			// Discard unfinished inner pairs to prevent crossing tags.
			for key, pos := range open {
				if pos >= j {
					delete(open, key)
				}
			}
		} else if end < len(line) && !word(before) && !unicode.IsSpace(after) {
			open[marker] = i
		}
	}
	return tags
}

// Leave sentence punctuation outside a bare link, but keep a closing
// parenthesis when its opener is part of the URL.
func bareURL(token string) string {
	depth, end := 0, 0
	for i := 0; i < len(token); i++ {
		switch token[i] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				continue
			}
			depth--
		case '.', ',', ';', '!':
			continue
		}
		end = i + 1
	}
	return token[:end]
}

func (f *formatter) inline(line string) {
	// Plain prose is common. Skip it before asking the regexp engine
	// for tokens, preserving the prefix for word-boundary checks.
	start := strings.IndexAny(line, "\\`[*_")
	// Without other markup the only possible tokens are bare URLs.
	// Once the link budget is exhausted the rest is escaped prose.
	limit := -1
	if start < 0 {
		limit = f.links
	}
	if h := strings.Index(line, "http"); h >= 0 && (start < 0 || h < start) {
		start = h
	}
	if start < 0 || limit == 0 {
		f.literal(line)
		return
	}
	tokens := inlineToken.FindAllStringIndex(line[start:], limit)
	for _, span := range tokens {
		span[0] += start
		span[1] += start
	}
	tags := emphasis(line, tokens)
	last := 0
	for i, span := range tokens {
		start, end := span[0], span[1]
		token := line[start:end]
		f.literal(line[last:start])
		switch token[0] {
		case '\\':
			f.literal(token[1:])
		case '`':
			f.out.WriteString("<code>")
			f.literal(token[1 : len(token)-1])
			f.out.WriteString("</code>")
		case '*', '_':
			if tags != nil && tags[i] != "" {
				f.out.WriteString(tags[i])
			} else {
				f.literal(token)
			}
		case '[':
			label, raw, _ := strings.Cut(token[1:len(token)-1], "](")
			if !f.link(raw, label) {
				f.literal(token)
			}
		default:
			raw := bareURL(token)
			if f.link(raw, raw) {
				token = token[len(raw):]
			}
			f.literal(token)
		}
		last = end
	}
	f.literal(line[last:])
}

// Both link styles share the same validation, escaping and per-body limit.
func (f *formatter) link(raw, label string) bool {
	if f.links == 0 {
		return false
	}
	f.links--
	if _, err := linkKey(raw); err != nil || strings.TrimSpace(label) == "" {
		return false
	}
	f.out.WriteString(`<a rel="ugc nofollow noreferrer" href="`)
	f.literal(raw)
	f.out.WriteString(`">`)
	f.literal(label)
	f.out.WriteString("</a>")
	return true
}
