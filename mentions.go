package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

const (
	commentMentionLimit = 16
	storyMentionLimit   = 64
)

var (
	usernameUpgrade = script("username_upgrade")
	mentionPrefix   = regexp.MustCompile("^[a-z0-9][a-z0-9_]{1,15}$")
)

const mentionSuggestLimit = 10

func mentionLimit(story bool) int {
	if story {
		return storyMentionLimit
	}
	return commentMentionLimit
}

// Mentions follow username boundaries and stay out of words and emails.
// The tokenizer already prevents matches inside code and links.
func mentionBoundary(line string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(line[:start])
		if r == '@' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) {
			return false
		}
	}
	if end < len(line) {
		r, _ := utf8.DecodeRuneInString(line[end:])
		if r == '@' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) {
			return false
		}
	}
	return true
}

// mentionNames returns unique canonical usernames that the renderer would
// turn into mention links. Notifications use the same rules and budget.
func mentionNames(text string, story bool) []string {
	var out bytes.Buffer
	var names []string
	seen := make(map[string]bool)
	f := formatter{
		out:      &out,
		mentions: mentionLimit(story),
		collect: func(name string) {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		},
	}
	f.render(text, story)
	return names
}

func mentionList(names []string) string { return strings.Join(names, " ") }

// Signed-in writers get a small prefix list for the @ mention menu. Invalid
// or short prefixes return an empty list so typing never produces an error.
func (q *request) mentionSuggestions() error {
	users := []string{}
	prefix := strings.ToLower(q.r.URL.Query().Get("q"))
	if q.User != nil && mentionPrefix.MatchString(prefix) {
		var err error
		users, err = redis.Strings(q.do("ZRANGEBYLEX", q.prefix+"usernames",
			"["+prefix, "("+prefix+"\xff", "LIMIT", 0, mentionSuggestLimit))
		if err != nil {
			return err
		}
		if users == nil {
			users = []string{}
		}
	}
	q.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	return json.NewEncoder(q.w).Encode(struct {
		Users []string `json:"users"`
	}{users})
}
