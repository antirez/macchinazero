package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

type duplicateStory struct {
	content
	Anonymous              bool
	Reviewed, Confirmation string `json:"-"`
}

func (d *duplicateStory) TooLong() bool { return utf8.RuneCountInString(d.Text) > 4000 }

func (d *duplicateStory) Price() int {
	if d.Anonymous {
		return 12
	}
	return baseStoryPrice
}

// Only the browser that submitted the draft can retrieve it on the target
// discussion. Neither its contents nor a bearer token belong in a permalink.
func (q *request) duplicateKey(id int64, receipt string) string {
	return q.prefix + "duplicate:" + q.sign("duplicate-draft", q.CSRF, num(id)+"."+receipt)
}

func (q *request) existingStory(result string, draft content, anonymous bool) error {
	id, err := parseID(strings.TrimPrefix(result, "duplicate:"))
	if err != nil {
		return err
	}
	original, err := q.get(id, "")
	if err != nil {
		return err
	}
	if original.Status != "live" && original.Status != "discussion" && original.Into == 0 {
		return bad("This discussion is no longer available.")
	}
	data, err := json.Marshal(duplicateStory{content: draft, Anonymous: anonymous})
	if err != nil {
		return err
	}
	receipt := token()
	if _, err := q.do("SET", q.duplicateKey(id, receipt), data, "EX", 60); err != nil {
		return err
	}
	q.setCookie("duplicate", receipt, 60)
	return q.publicationResult(original.Permalink(), http.StatusOK)
}

// Bind the exception to the community, link, byline and reviewed version.
// Title and text remain editable independently of the comment draft.
func (q *request) separateOwner(sub, hash, byline, reviewed string) string {
	return strings.Join([]string{q.CSRF, sub, hash, byline, reviewed}, ".")
}

func (q *request) reviewedLink(f url.Values, sub, hash string) bool {
	owner := q.separateOwner(sub, hash, f.Get("byline"), f.Get("reviewed"))
	_, ok := q.check(f.Get("separate"), "separate", owner, q.Now, 86400)
	return ok && f.Get("confirm") == "separate"
}

func (p *page) readDuplicate(receipt string) error {
	root := p.Story
	raw, err := redis.Bytes(p.do("GETDEL", p.duplicateKey(root.ID, receipt)))
	if err == redis.ErrNil {
		return nil
	}
	if err != nil {
		return err
	}
	d := &duplicateStory{}
	if err := json.Unmarshal(raw, d); err != nil {
		return err
	}
	p.setCookie("duplicate", "", -1)
	p.Duplicate = d
	if p.User == nil || root.Status != "live" {
		return nil
	}
	hash, err := linkKey(d.URL)
	if err != nil {
		return err
	}
	byline := "named"
	if d.Anonymous {
		byline = "anonymous"
	}
	d.Reviewed = num(root.ID) + ":" + num(root.Version)
	d.Confirmation = p.issue("separate", p.separateOwner(root.Sub, hash, byline, d.Reviewed), p.Now)
	return nil
}

func (p *page) SuggestUpvote() bool {
	return p.User != nil && p.User.Balance >= 2 && p.Story.Author != p.User.Name &&
		p.Story.Status == "live" && p.Story.Vote == "" && !(row{p, p.Story}).VotingClosed()
}
