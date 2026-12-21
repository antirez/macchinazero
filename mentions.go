package main

import (
	"bytes"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Avoid loading the editor on feeds containing only headlines.
func (p *page) MentionEditor() bool {
	switch p.View {
	case "submit", "edit", "edit-comment", "anonymous-comment", "post-retry":
		return true
	case "thread":
		return p.User != nil
	case "feed":
		if p.User != nil {
			for _, it := range p.Items {
				if !it.Story() {
					return true
				}
			}
		}
	}
	return false
}

// Keep the alias stricter than the explicit syntax. In particular neither
// an email address nor a fragment of a path is a mention.
func mentionName(line string, start, end int) string {
	before, _ := utf8.DecodeLastRuneInString(line[:start])
	if start > 0 && !unicode.IsSpace(before) && (line[start] == '@' || !strings.ContainsRune("([{\"'“‘«*", before)) {
		return ""
	}
	after, _ := utf8.DecodeRuneInString(line[end:])
	if word(after) || strings.ContainsRune("/@-", after) {
		return ""
	}
	if after == '.' {
		next, _ := utf8.DecodeRuneInString(line[end+1:])
		if word(next) {
			return ""
		}
	}
	if line[start] == '@' {
		start++
	} else {
		start += 2
	}
	name := strings.ToLower(line[start:end])
	if !username.MatchString(name) {
		return ""
	}
	return name
}

func (it *item) mentionsUser(name string) bool {
	return strings.Contains(" "+it.mentions+" ", " "+name+" ")
}

// Use the rendering lexer for notifications too. Code, labelled links and
// bare URLs must never turn into inbox events. Bound work in the publish
// transaction even for a long article containing thousands of names.
func mentionCandidates(text string, story bool) (string, error) {
	if !strings.Contains(text, "u/") && !strings.Contains(text, "@") {
		return "", nil
	}
	var buf bytes.Buffer
	var names []string
	f := formatter{out: &buf, collect: &names}
	f.render(text, story)
	if len(names) > 16 {
		return "", bad("Mention at most 16 different users per post or comment.")
	}
	return strings.Join(names, " "), nil
}

func (f *formatter) mention(line string, start, end int) {
	name := mentionName(line, start, end)
	if name == "" || (f.published != nil && !f.published.mentionsUser(name)) {
		f.literal(line[start:end])
		return
	}
	if f.collect != nil {
		if len(*f.collect) <= 16 && !slices.Contains(*f.collect, name) {
			*f.collect = append(*f.collect, name)
		}
		return
	}
	// The username grammar admits only lowercase ASCII, digits and underscores.
	f.out.WriteString(`<a class="mention" href="/u/` + name + `">u/` + name + `</a>`)
}
