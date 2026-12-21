package main

import (
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

const (
	linkTextLimit  = 5000
	storyTextLimit = 100000
	baseStoryPrice = 4
)

// Inclusive upper bounds. The editor reads this same table from the form.
// Count Unicode code points after normalizing the browser's CRLF line breaks.
type storyTier struct{ Limit, Price int }

var storyTiers = [...]storyTier{
	{linkTextLimit, baseStoryPrice}, {20000, 6}, {50000, 8}, {storyTextLimit, 10},
}

func storyPrice(text string) int {
	n := utf8.RuneCountInString(text)
	for _, tier := range storyTiers {
		if n <= tier.Limit {
			return tier.Price
		}
	}
	return 0 // Over the limit. Never bill an invalid draft.
}

func storyText(raw, link string) (string, error) {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if link != "" {
		if text != "" && !validText(text, linkTextLimit) {
			return "", bad("Use up to 5,000 characters with a link. Leave the URL empty for a longer story.")
		}
	} else if !validText(text, storyTextLimit) {
		return "", bad("Add a link or up to 100,000 characters of text.")
	}
	return text, nil
}

// Keep normal listing reads and RSS bounded even with fifty long articles.
// Only the short opening goes in the regular body. The publication or edit
// script commits the full text on the primary together with the charge.
func splitStory(text string) (opening, article string, price int) {
	price = storyPrice(text)
	if price <= baseStoryPrice {
		return text, "", price
	}
	// Cut only on a code point boundary, without allocating a rune slice.
	end := 0
	for range 1000 {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	return strings.TrimSpace(text[:end]) + "…", text, price
}

func (s *store) loadArticle(it *item) error {
	if !it.article || it.Status != "live" {
		return nil
	}
	text, err := redis.String(s.do("GET", s.prefix+"i:"+num(it.ID)+":article"))
	if err == redis.ErrNil {
		// The article was shortened or removed during this read. Never
		// present its opening as the full text in the editor or export.
		return bad("This story changed. Please reload.")
	}
	if err == nil {
		it.Text = text
	}
	return err
}

func (q *request) publicationRequest() bool {
	path := q.r.URL.Path
	if q.r.Method != "POST" {
		return false
	}
	switch q.r.Header.Get("X-Fragment") {
	case "story":
		return path == "/submit" || path == "/edit" || path == "/anonymous"
	case "comment":
		return path == "/comment" || path == "/anonymous/comment" || path == "/edit"
	}
	return false
}

// Enhanced editors need a receipt before leaving the page or clearing a
// draft. A regular form still follows the redirect.
func (q *request) publicationResult(path string, status int) error {
	if !q.publicationRequest() {
		return q.redirect(path)
	}
	q.w.Header().Set("Location", path)
	q.w.WriteHeader(status)
	return nil
}

func (p *page) WritingMode() bool {
	return p.User != nil && (p.View == "edit" || (p.View == "submit" && p.Path == "/submit"))
}

// Scope new drafts to a community and edits to a story. Both belong to
// the account independently of session renewal.
func (p *page) DraftKey() string {
	if p.View == "edit" {
		return p.sign("edit-draft", p.User.Name, num(p.User.Serial)+"."+num(p.Target.ID))
	}
	return p.sign("draft", p.User.Name, num(p.User.Serial)+"."+p.Sub)
}

// Parent IDs distinguish individual reply slots in this browser.
func (p *page) CommentDraftKey() string {
	if p.User == nil || (p.View != "feed" && p.View != "thread") {
		return ""
	}
	return p.sign("comment-draft", p.User.Name, num(p.User.Serial))
}

type storyForm struct {
	Writer bool
	content
	Tiers               []storyTier
	Paid, Charge, Extra int
}

func (p *page) StoryForm() storyForm {
	f := storyForm{Tiers: storyTiers[:], Writer: p.WritingMode()}
	if p.Target != nil {
		f.content = p.Target.content
		f.Paid = max(baseStoryPrice, p.Target.storyPaid)
	}
	if p.Submission != nil {
		f.content = *p.Submission
	}
	price := storyPrice(f.Text)
	f.Charge = max(0, price-f.Paid)
	f.Extra = max(0, price-baseStoryPrice)
	return f
}

// A quote acknowledges a price, never sets one. Older tabs and browsers
// without JS get a second submit with the draft and correct price intact.
func (q *request) confirmStoryPrice(f url.Values, it *item, draft content) (bool, error) {
	if len(draft.Text) <= linkTextLimit {
		return false, nil
	}
	if it.ID != 0 && (f.Get("version") != num(it.Version) || q.Now-it.Time >= editWindow) {
		return true, bad("This draft is out of date. Reload the story before editing.")
	}
	p := &page{request: q, Submission: &draft, Path: "/submit", View: "submit", Sub: it.Sub, Title: q.lang.text("title.submit_to", communityLabel(it.Sub))}
	editing := it.ID != 0
	if editing {
		p.Path, p.View, p.Title, p.Target = "/edit", "edit", q.lang.text("title.edit_story"), it
	}
	cost := p.StoryForm().Charge
	confirmed := len(f["price"]) == 1 && f.Get("price") == num(int64(cost))
	if cost == 0 || (!editing && cost == baseStoryPrice) || (confirmed && q.User.Balance >= int64(cost)) {
		return false, nil
	}
	p.Message = q.lang.text("notice.this_length_costs_d_streetcred_check_the", cost)
	if editing {
		p.Message = q.lang.text("notice.this_edit_costs_d_extra_streetcred_for", cost)
		if err := p.loadPins(it, false); err != nil {
			return true, err
		}
	}
	if q.User.Balance < int64(cost) {
		p.Message = q.lang.text("notice.you_need_d_streetcred_for_this_length", cost)
	}
	if q.publicationRequest() {
		return true, bad(p.Message)
	}
	return true, q.render(http.StatusOK, p)
}

// A share is untrusted input, never a submission. Some senders put the
// link in text instead of url. Ignore prose and ambiguous multi-link text.
func (p *page) sharedLink(args url.Values) {
	p.Path, p.Return = "/submit", "/submit"
	link := strings.TrimSpace(args.Get("url"))
	if link == "" {
		for _, word := range strings.Fields(args.Get("text")) {
			if _, err := linkKey(word); err != nil {
				continue
			}
			if link != "" && link != word {
				link = ""
				break
			}
			link = word
		}
	}
	if _, err := linkKey(link); err != nil {
		p.Message = p.lang.text("story_form.invalid_share")
		return
	}
	title := strings.Join(strings.Fields(args.Get("title")), " ")
	if title == link || !validText(title, 140) {
		title = ""
	}
	if p.User == nil {
		// Only carry the two validated fields through login.
		p.Return = "/share?" + url.Values{"url": {link}, "title": {title}}.Encode()
		return
	}
	p.Incoming = true
	p.Submission = &content{URL: link, Title: title}
}
