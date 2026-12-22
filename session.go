package main

import (
	"strings"

	"github.com/gomodule/redigo/redis"
)

const (
	// Browsers cap persistent cookies. Renew on the first page view
	// after a day, so a regular reader has no fixed sign-out date.
	sessionTTL     = 400 * 86400
	sessionRenewal = 86400
)

type loginSession struct {
	*account
	csrf    string
	renewAt int64
}

func (q *request) startSession(user *account) error {
	return q.commitSession(user, nil)
}

func (q *request) commitSession(user *account, use *passkeyUse) error {
	sid := token()
	csrf := q.sign("form", sid, "")
	args := []any{"login", user.Name, digest(sid), user.keyHash,
		user.generation(), sessionTTL, csrf, q.Now + sessionRenewal}
	if use != nil {
		args = append(args, use.id, use.previous, use.updated)
	}
	if _, err := q.run(sessions, args...); err != nil {
		return err
	}
	q.setCookie("session", sid, sessionTTL)
	q.CSRF, q.User = csrf, user
	return nil
}

// Parallel tabs holding the same old cookie must receive the same successor.
// Redis sees only digests of the secrets. The session's CSRF value stays
// stable, including for previously rendered forms and key confirmations.
func (s *store) nextSessionToken(sid string) string {
	return s.sign("renew-session", sid, "")
}

func (s *store) session(sid string) (*loginSession, error) {
	raw, err := redis.String(s.do("GET", s.prefix+"session:"+digest(sid)))
	retrying := strings.HasPrefix(raw, ">")
	if retrying {
		// During the short overlap the old token is usable only if the
		// replacement still exists. Logout and eviction revoke both.
		next := digest(s.nextSessionToken(sid))
		if raw != ">"+next {
			return nil, nil
		}
		raw, err = redis.String(s.do("GET", s.prefix+"session:"+next))
		if strings.HasPrefix(raw, ">") {
			// A second rotation has already superseded both tokens.
			return nil, nil
		}
	}
	if err == redis.ErrNil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record, _, pending := strings.Cut(raw, "|")
	name, rest, _ := strings.Cut(record, ":")
	generation, renewal, _ := strings.Cut(rest, ":")
	user, err := s.lookup(name)
	if err != nil {
		return nil, err
	}
	if generation != user.generation() {
		return nil, nil
	}
	if pending && !retrying {
		if _, err := s.run(sessions, "confirm", name, digest(sid), user.keyHash); err != nil {
			return nil, err
		}
	}
	csrf, deadline, _ := strings.Cut(renewal, ":")
	if csrf == "" {
		// Earlier records contain just name:generation. Upgrade on the
		// next page view without breaking a form open during deployment.
		csrf = s.sign("form", sid, "")
	}
	session := &loginSession{account: user, csrf: csrf, renewAt: number(deadline)}
	if retrying {
		session.renewAt = 0
	}
	return session, nil
}

// Renew just before committing a successful page. Polls, static assets,
// feed readers and rejected requests never keep a device signed in.
func (q *request) renewSession() error {
	sid := q.cookie("session")
	next := q.nextSessionToken(sid)
	state, err := q.run(sessions, "renew", q.viewer(), digest(sid), q.User.keyHash,
		q.User.generation(), sessionTTL, q.CSRF, q.Now+sessionRenewal, digest(next))
	if err != nil {
		return err
	}
	if state == "ok" {
		q.setCookie("session", next, sessionTTL)
	}
	return nil
}
