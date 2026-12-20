package main

import (
	"net/url"
	"strings"

	"github.com/gomodule/redigo/redis"
)

func (a *app) OperatorName() string { return a.operator }
func (a *app) HasContact() bool     { return a.operator != "" }
func (a *app) Screening() bool      { return a.model != nil }

var privacyMail = script("privacy", "authority")

type privateNote struct {
	ID, Contact, Text string
	Time              int64
}

// The privacy inbox belongs to one named operator. An ordinary moderator
// cannot read it, and role changes are checked again on the primary.
func (q *request) PrivacyOperator() bool {
	return q.User != nil && q.User.Mod && q.User.Name == q.operator
}

func (p *page) privacyPage() error {
	p.Title, p.View = p.lang.text("title.privacy"), "privacy"
	if p.Path == "/privacy/requests" {
		if !p.PrivacyOperator() {
			return missing()
		}
		p.Title, p.View = p.lang.text("title.privacy_requests"), "privacy-requests"
		c := p.primary.Get()
		defer c.Close()
		rows, err := redis.Values(privacyMail.Do(c, p.prefix, "list", p.Now, p.operator, p.viewer()))
		if err != nil {
			return err
		}
		for _, row := range rows {
			fields, err := redis.Values(row, nil)
			if err != nil {
				return err
			}
			var msg privateNote
			if _, err = redis.Scan(fields, &msg.ID, &msg.Time, &msg.Contact, &msg.Text); err != nil {
				return err
			}
			p.Notes = append(p.Notes, msg)
		}
	}
	return nil
}

func (q *request) privacyAction(path string, f url.Values) error {
	if path == "/privacy/requests" {
		if !q.PrivacyOperator() {
			return missing()
		}
		if _, err := q.run(privacyMail, "close", q.Now, q.operator, q.viewer(), f.Get("id")); err != nil {
			return err
		}
		return q.redirect(path)
	}
	contact, text := strings.TrimSpace(f.Get("contact")), strings.TrimSpace(f.Get("message"))
	if !validText(contact, 200) || strings.ContainsAny(contact, "\n\r\t") || !validText(text, 2000) {
		return bad("Include a private way to reach you and a message of up to 2,000 characters.")
	}
	if _, err := q.run(privacyMail, "send", q.Now, q.operator, q.source, token(), contact, text); err != nil {
		return err
	}
	return q.render(200, &page{request: q, View: "message", Title: q.lang.text("notice.request_received"), Message: q.lang.text("notice.your_message_was_delivered_to_the_site")})
}
