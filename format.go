package main

import (
	"html/template"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Comments, story text and previews share one renderer. Text always goes
// through literal(), including code and link labels. Only the renderer
// supplies tags, class names and attributes.
type formatter struct {
	out               strings.Builder
	links, highlights int
}

func (f *formatter) literal(s string) {
	f.out.WriteString(template.HTMLEscapeString(s))
}

const fence = "```"

func body(text string) template.HTML {
	// Bound validation work and extra markup across the entire body.
	f := formatter{links: 16, highlights: 128}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	plain := false
	for len(lines) > 0 {
		line := lines[0]
		lines = lines[1:]
		switch {
		case len(line) >= 2*len(fence) && strings.HasPrefix(line, fence) && strings.HasSuffix(line, fence):
			f.code(line[len(fence):len(line)-len(fence)], false)
		case strings.HasPrefix(line, fence):
			// A missing closing fence keeps the rest literal, including
			// unfinished code in a preview. Never echo the language as HTML.
			lang := strings.TrimSpace(line[len(fence):])
			n := 0
			for n < len(lines) && strings.TrimSpace(lines[n]) != fence {
				n++
			}
			f.code(strings.Join(lines[:n], "\n"), strings.EqualFold(lang, "c"))
			lines = lines[min(n+1, len(lines)):]
		case strings.HasPrefix(line, "    "):
			code := []string{line[4:]}
			for len(lines) > 0 && strings.HasPrefix(lines[0], "    ") {
				code = append(code, lines[0][4:])
				lines = lines[1:]
			}
			f.code(strings.Join(code, "\n"), false)
		case strings.HasPrefix(line, ">"):
			f.out.WriteString("<q>")
			f.inline(strings.TrimSpace(line[1:]))
			f.out.WriteString("</q>")
		default:
			if plain {
				f.out.WriteByte('\n')
			}
			f.inline(line)
			plain = true
			continue
		}
		plain = false
	}
	return template.HTML(f.out.String())
}

// Consume a labelled link as one token, before looking for bare URLs or
// emphasis inside it. Allow a balanced pair of parentheses in a URL path.
const urlChar = "[^\\s<>\"'`()]"

var inlineToken = regexp.MustCompile(
	"\\\\[\\\\*>`]|" +
		"`[^`]+`|" +
		`\[[^\[\]]+\]\(https?://(?:` + urlChar + `|\(` + urlChar + `*\))+\)|` +
		"https?://[^\\s<>\"'`]+|" +
		`\*+`)

func word(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// Match only complete, same-line pairs. In "a*b", "2 * 3" or "* item"
// neither star qualifies. A newer opener supersedes an unmatched one.
func emphasis(line string, tokens [][]int) []string {
	var open [3]int // Index plus one, by delimiter width.
	var tags []string
	for i, span := range tokens {
		start, end := span[0], span[1]
		width := end - start
		if line[start] != '*' || width > 2 {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(line[:start])
		after, _ := utf8.DecodeRuneInString(line[end:])
		if j := open[width]; j != 0 && !unicode.IsSpace(before) && !word(after) {
			if tags == nil {
				tags = make([]string, len(tokens))
			}
			if width == 1 {
				tags[j-1], tags[i] = "<em>", "</em>"
			} else {
				tags[j-1], tags[i] = "<strong>", "</strong>"
			}
			// Discard an unfinished inner pair to prevent crossing tags.
			if open[3-width] > j {
				open[3-width] = 0
			}
			open[width] = 0
		} else if end < len(line) && !word(before) && !unicode.IsSpace(after) {
			open[width] = i + 1
		}
	}
	return tags
}

func (f *formatter) inline(line string) {
	tokens := inlineToken.FindAllStringIndex(line, -1)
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
		case '*':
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
			raw := strings.TrimRight(token, ".,;!)")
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

// Small lexical highlighter for explicit C fences. Strings and comments
// take precedence over identifiers. Other languages remain plain code.
var cToken = regexp.MustCompile(`//[^\n]*|(?s:/\*.*?(?:\*/|\z))|"(?:\\.|[^"\\\n])*"?|'(?:\\.|[^'\\\n])*'?|#[ \t]*[A-Za-z_]+|[A-Za-z_]\w*|[0-9][\w.]*`)

func cStyle(s string) string {
	switch s[0] {
	case '/':
		return "comment"
	case '\'', '"':
		return "string"
	case '#':
		return "keyword"
	}
	if s[0] >= '0' && s[0] <= '9' {
		return "number"
	}
	switch s {
	case "auto", "break", "case", "char", "const", "continue", "default", "do",
		"double", "else", "enum", "extern", "float", "for", "goto", "if", "inline",
		"int", "long", "register", "restrict", "return", "short", "signed", "sizeof", "static", "struct",
		"switch", "typedef", "union", "unsigned", "void", "volatile", "while",
		"_Bool", "bool", "true", "false", "NULL":
		return "keyword"
	}
	return ""
}

func (f *formatter) code(src string, highlight bool) {
	f.out.WriteString("<pre><code>")
	last := 0
	if highlight && f.highlights > 0 {
		for _, span := range cToken.FindAllStringIndex(src, -1) {
			token := src[span[0]:span[1]]
			class := cStyle(token)
			if class == "" {
				continue
			}
			f.literal(src[last:span[0]])
			f.out.WriteString(`<span class="c-` + class + `">`)
			f.literal(token)
			f.out.WriteString("</span>")
			last = span[1]
			f.highlights--
			if f.highlights == 0 {
				break
			}
		}
	}
	f.literal(src[last:])
	f.out.WriteString("</code></pre>")
}
