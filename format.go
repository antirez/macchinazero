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
	published         *item
	collect           *mentionSet
	collectURL        func(string)
	compact           bool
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

// Look past blank lines only inside an ordered list. Leave the gap for
// the enclosing block unless the next marker belongs to this list.
func listGap(lines []string, tag string) int {
	if tag != "ol" {
		return 0
	}
	n := 0
	for n < len(lines) && strings.Trim(lines[n], " \t") == "" {
		n++
	}
	if n > 0 && n < len(lines) && numbered.MatchString(lines[n]) {
		return n
	}
	return 0
}

// An indented marker belongs to the preceding item. Only the outer list
// (parent == -1) can start a sublist, so recursion stops there.
func (f *formatter) list(lines []string, parent int, tag string, story bool) []string {
	f.out.WriteString("<" + tag + ">")
	for len(lines) > 0 {
		gap := listGap(lines, tag)
		kind, match := listMarker(lines[gap], story)
		if kind != tag || len(match[1]) <= parent {
			break
		}
		// The body uses pre-wrap. Keep the author's space between items.
		for range gap {
			f.out.WriteByte('\n')
		}
		lines = lines[gap+1:]
		f.out.WriteString("<li>")
		f.inline(match[2])
		if parent == -1 && len(lines) > 0 {
			if child, next := listMarker(lines[listGap(lines, tag)], story); next != nil && len(next[1]) > len(match[1]) {
				lines = f.list(lines, len(match[1]), child, story)
			}
		}
		f.out.WriteString("</li>")
	}
	f.out.WriteString("</" + tag + ">")
	return lines
}

func body(text string) template.HTML {
	return formattedBody(text, false, nil)
}

func storyBody(text string) template.HTML {
	return formattedBody(text, true, nil)
}

func (it *item) BodyHTML() template.HTML {
	return formattedBody(it.Text, it.Story(), it)
}

func formattedBody(text string, story bool, published *item) template.HTML {
	var out bytes.Buffer
	renderBody(&out, text, story, published)
	return template.HTML(out.String())
}

func bodyLinkLimit(story bool) int {
	if story {
		return 128
	}
	return 16
}

func renderBody(out *bytes.Buffer, text string, story bool, published *item) {
	f := formatter{out: out, links: bodyLinkLimit(story), highlights: 128, published: published}
	if story {
		f.highlights = 2048
	}
	f.render(text, story)
}

// Plain lines continue a quote. A repeated marker is optional, and a
// marker on its own keeps a blank line inside the quote.
func (f *formatter) quote(lines []string, story bool) []string {
	n := 1
	for n < len(lines) {
		line := lines[n]
		if strings.Trim(line, " \t") == "" || strings.HasPrefix(line, fence) || strings.HasPrefix(line, "    ") ||
			story && (strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ") || line == "---") {
			break
		}
		if tag, _ := listMarker(line, story); tag != "" {
			break
		}
		n++
	}
	rest := lines[n:]
	// Replace just the first empty line before a response with a short gap.
	if len(rest) > 1 && strings.Trim(rest[0], " \t") == "" {
		f.out.WriteString(`<q class="spaced">`)
		rest = rest[1:]
	} else {
		f.out.WriteString("<q>")
	}
	for i, line := range lines[:n] {
		if i > 0 {
			f.out.WriteByte('\n')
		}
		text := strings.TrimSpace(strings.TrimPrefix(line, ">"))
		f.inlineText(text, strings.HasPrefix(line, ">@") || strings.HasPrefix(line, ">#"))
	}
	f.out.WriteString("</q>")
	return rest
}

func chatNewlines(text string) string {
	text = strings.ReplaceAll(text, "\u2028", "\n")
	return strings.ReplaceAll(text, "\u2029", "\n")
}

// Empty-looking lines must not bypass chat spacing or pricing. Check whole
// lines so formatting characters in visible text (including emoji) survive.
func blankChatLine(line string) bool {
	return strings.TrimFunc(line, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || r == '\u2800' || r == '\u3164'
	}) == ""
}

func chatBody(text string) template.HTML {
	var out bytes.Buffer
	f := formatter{out: &out, links: 16, highlights: 128, compact: true}
	f.render(chatNewlines(text), false)
	return template.HTML(out.String())
}

func (f *formatter) render(text string, story bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	plain, blank := false, false
	for len(lines) > 0 {
		line := lines[0]
		// Code blocks consume their own lines, preserving their spacing.
		if f.compact && blankChatLine(line) {
			if plain && blank {
				lines = lines[1:]
				continue
			}
			line = ""
		}
		tag, _ := listMarker(line, story)
		quote := strings.HasPrefix(line, ">")
		// With pre-wrap the final newline ends the preceding line.
		// Finish an explicit empty line before a list or quote, too.
		if quote || tag != "" {
			if plain && blank {
				f.out.WriteByte('\n')
			}
			if quote && f.compact {
				// Chat quotes cover one line. The next line is a separate
				// message line and keeps the room's compact spacing.
				f.out.WriteString("<q>")
				f.inline(strings.TrimSpace(line[1:]))
				f.out.WriteString("</q>")
				lines = lines[1:]
			} else if quote {
				lines = f.quote(lines, story)
			} else {
				lines = f.list(lines, -1, tag, story)
			}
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
		`(?:[us]/|@)[A-Za-z0-9][A-Za-z0-9_]*|#[A-Za-z][A-Za-z0-9_]*|\*+|_+`)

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
	f.inlineText(line, false)
}

// The quote marker does not count as whitespace before an @ or # alias.
func (f *formatter) inlineText(line string, joinedQuote bool) {
	// Plain prose is common. Skip it before asking the regexp engine
	// for tokens, preserving the prefix for word-boundary checks.
	start := strings.IndexAny(line, "\\`[*_@#")
	for _, prefix := range []string{"u/", "s/"} {
		if pos := strings.Index(line, prefix); pos >= 0 && (start < 0 || pos < start) {
			start = pos
		}
	}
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
		case 'u', '@', 's', '#':
			if joinedQuote && start == 0 {
				f.literal(token)
			} else {
				f.mention(line, start, end)
			}
		case '*', '_':
			if tags != nil && tags[i] != "" {
				f.out.WriteString(tags[i])
			} else {
				f.literal(token)
			}
		case '[':
			label, raw, _ := strings.Cut(token[1:len(token)-1], "](")
			if !f.link(raw, label, false) {
				f.literal(token)
			}
		default:
			raw := bareURL(token)
			if f.link(raw, raw, true) {
				token = token[len(raw):]
			}
			f.literal(token)
		}
		last = end
	}
	f.literal(line[last:])
}

// Both link styles share the same validation, escaping and per-body limit.
func (f *formatter) link(raw, label string, bare bool) bool {
	if f.links == 0 {
		return false
	}
	f.links--
	if _, err := linkKey(raw); err != nil || strings.TrimSpace(label) == "" {
		return false
	}
	if bare {
		if f.collectURL != nil {
			f.collectURL(linkPage(raw))
		}
		if f.published != nil {
			if link := f.published.smart[linkPage(raw)]; link.Title != "" {
				f.smartAnchor(raw, link)
				return true
			}
		}
	}
	f.out.WriteString(`<a rel="ugc nofollow noreferrer" href="`)
	f.literal(raw)
	f.out.WriteString(`">`)
	f.literal(label)
	f.out.WriteString("</a>")
	return true
}
