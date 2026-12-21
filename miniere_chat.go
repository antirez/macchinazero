package main

import (
	"encoding/json"
	"html/template"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

var mineMessages = script("mine_chat")

type mineChatPage struct {
	Status  string
	Seq     int
	Lines   []json.RawMessage `json:",omitempty"`
	Avatars []template.HTML   `json:",omitempty"`
}

func (q *request) mineChat(f url.Values) error {
	id := f.Get("id")
	if q.User == nil || id == "" || len(id) > 64 {
		return missing()
	}
	after, err := strconv.ParseUint(f.Get("after"), 10, 32)
	if err != nil {
		return bad("Invalid message number.")
	}
	text := strings.TrimSpace(f.Get("text"))
	if f.Has("text") && (text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 160 || strings.IndexFunc(text, unicode.IsControl) >= 0) {
		return bad("Send a single line of up to 160 characters.")
	}
	c := q.primary.Get()
	defer c.Close()
	row, err := redis.Values(mineMessages.Do(c, q.prefix, q.User.Name, id, q.Now, after, text))
	if err != nil {
		return err
	}
	var page mineChatPage
	row, err = redis.Scan(row, &page.Status)
	if err != nil {
		return err
	}
	if page.Status == "ok" {
		var lines [][]byte
		var names, art []string
		if _, err = redis.Scan(row, &page.Seq, &lines, &names, &art); err != nil {
			return err
		}
		for _, line := range lines {
			page.Lines = append(page.Lines, json.RawMessage(line))
		}
		for i, pixels := range art {
			page.Avatars = append(page.Avatars, avatar(names[i], pixels))
		}
	}
	q.w.Header().Set("Content-Type", "application/json")
	q.w.Header().Set("Cache-Control", "no-store")
	return json.NewEncoder(q.w).Encode(page)
}
