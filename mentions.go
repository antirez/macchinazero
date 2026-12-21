package main

import (
	"bytes"
	"maps"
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

// All three lists are already sorted for this viewer. Keep the first
// occurrence so a subscription wins over any founding role.
func (p *page) MentionCommunities() string {
	if p.User == nil {
		return ""
	}
	var names []string
	seen := make(map[string]bool)
	for _, group := range [][]string{p.Followed, p.User.Creates, p.User.Founds} {
		for _, name := range group {
			if !seen[name] {
				names = append(names, name)
				seen[name] = true
			}
		}
	}
	return strings.Join(names, " ")
}

// Keep the alias stricter than the explicit syntax. In particular neither
// an email address nor a fragment of a path is a mention.
func mentionName(line string, start, end int, community bool) string {
	alias := line[start] == '@' || line[start] == '#'
	before, _ := utf8.DecodeLastRuneInString(line[:start])
	if start > 0 && !unicode.IsSpace(before) && (alias || !strings.ContainsRune("([{\"'“‘«*", before)) {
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
	if alias {
		start++
	} else {
		start += 2
	}
	name := strings.ToLower(line[start:end])
	if community {
		if !communityName.MatchString(name) {
			return ""
		}
	} else if !username.MatchString(name) {
		return ""
	}
	return name
}

func (it *item) mentionsUser(name string) bool {
	return strings.Contains(" "+it.mentions+" ", " "+name+" ")
}

// Collect both kinds of links in one formatting pass. Only user names
// are ever sent to the notification code.
type mentionSet struct {
	users       []string
	communities map[string]bool
}

func mentionCandidates(text string, story bool) (users, communities string, err error) {
	if !strings.ContainsAny(text, "@#") && !strings.Contains(text, "u/") && !strings.Contains(text, "s/") {
		return "", "", nil
	}
	var buf bytes.Buffer
	var names mentionSet
	f := formatter{out: &buf, collect: &names}
	f.render(text, story)
	if len(names.users) > 16 {
		return "", "", bad("Mention at most 16 different users per post or comment.")
	}
	return strings.Join(names.users, " "), strings.Join(slices.Sorted(maps.Keys(names.communities)), " "), nil
}

func (f *formatter) mention(line string, start, end int) {
	community := line[start] == 's' || line[start] == '#'
	name := mentionName(line, start, end, community)
	if name == "" || (f.published != nil && !f.published.hasMention(name, community)) {
		f.literal(line[start:end])
		return
	}
	if c := f.collect; c != nil {
		if community {
			if c.communities == nil {
				c.communities = make(map[string]bool)
			}
			c.communities[name] = true
		} else if len(c.users) <= 16 && !slices.Contains(c.users, name) {
			c.users = append(c.users, name)
		}
		return
	}
	// Both grammars allow only ASCII letters, digits and (for users) underscores.
	tag := "u/" + name
	if community {
		tag = "s/" + name
	}
	f.out.WriteString(`<a class="mention" href="/` + tag + `">` + tag + `</a>`)
}

func (it *item) hasMention(name string, community bool) bool {
	if community {
		return it.communityTags[name]
	}
	return it.mentionsUser(name)
}
