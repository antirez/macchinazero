package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
)

var (
	retire      = calendarScript("retire", 1, "ledger", "founding_team", "holds", "revoke")
	erase       = calendarScript("erase", 0, "authority", "ballots", "revoke")
	eraseItem   = script("erase_item", "front", "inbox")
	indexMember = script("member_index")
)

// Names are normalized before registration and cannot be reused. This is
// the only long-lived identifier in the off-site reservation journal.
func (s *store) retiredID(name string) string { return s.sign("retired", "", name) }

func (q *request) deletionOwner() string {
	return q.CSRF + "." + q.viewer() + "." + q.User.generation() + "." + num(q.User.Serial)
}

func (q *request) deleteAccount(f url.Values) error {
	if f.Get("decision") != "delete" {
		return q.redirect("/account")
	}
	if _, ok := q.check(f.Get("confirmation"), "delete-account", q.deletionOwner(), q.Now, 600); !ok {
		return bad("This confirmation expired. Open Delete account again.")
	}
	if !q.User.accepts(strings.TrimSpace(f.Get("key"))) {
		return bad("Incorrect access key.")
	}
	receipt := token()
	if err := q.retireAccount(q.User, q.Now, digest(receipt)); err != nil {
		return err
	}
	q.setCookie("session", "", -1)
	q.setCookie("guest", "", -1)
	q.setCookie("receipt", receipt, 30*86400)
	q.w.Header().Set("Clear-Site-Data", `"cache", "storage"`)
	q.User = nil
	return q.redirect("/account/deleted")
}

func (s *store) retireAccount(u *account, now int64, receipt string) error {
	_, err := s.run(retire, "retire", now, u.Name, u.keyHash, u.Serial, s.retiredID(u.Name), receipt)
	return err
}

func (q *request) Mirrored() bool { return q.mirror }

// The browser holds a random receipt, never a username or journal number.
// Losing it cannot undo a deletion or expose the former account.
func (q *request) deletionStatus() error {
	receipt := q.cookie("receipt")
	if receipt == "" {
		return missing()
	}
	state, err := redis.String(q.do("GET", q.prefix+"receipt:"+digest(receipt)))
	if err == redis.ErrNil {
		return missing()
	}
	if err != nil {
		return err
	}
	done := number(state) > 0
	if done && q.mirror {
		synced, err := redis.Int64(q.do("GET", q.prefix+"retired-synced"))
		if err != nil && err != redis.ErrNil {
			return err
		}
		done = synced >= number(state)
	}
	p := &page{request: q, Title: q.lang.text("title.deletion_in_progress"), View: "deleted", Path: "/account/deleted"}
	if done {
		p.Title = q.lang.text("title.account_deleted")
		p.Message = "complete"
	}
	return q.render(200, p)
}

// Work is ordered and resumable. Only acknowledge the item after the
// original body has also gone from its own shard. ARDEL/HDEL are idempotent.
func (s *store) eraseStep(now int64) (bool, error) {
	names, err := redis.Strings(s.do("ZRANGE", s.prefix+"erasing", 0, 0))
	if err != nil || len(names) == 0 {
		return false, err
	}
	name := names[0]
	result, err := s.run(erase, now, name)
	if err != nil || result == "wait" {
		return false, err
	}
	if result == "done" || result == "more" {
		return true, nil
	}
	id, err := parseID(result)
	if err != nil {
		return false, err
	}
	items, err := s.metadata([]int64{id}, "")
	if err != nil {
		return false, err
	}
	it := items[0]
	d, key, slot := s.location(it)
	// Old stories don't store search terms until the first edit.
	if it.Story() && it.Status == "live" {
		if err := s.loadBodies(d, items); err != nil {
			return false, err
		}
	}
	result, err = s.run(eraseItem, name, id, strings.Join(terms(it.Title), " "), now)
	if err != nil || result != "purge" {
		return result == "done", err
	}
	c := d.pool.Get()
	_, err = c.Do(d.del, key, slot)
	c.Close()
	if err != nil {
		return false, err
	}
	_, err = s.do("ZREM", s.prefix+"erase-items:"+name, id)
	return true, err
}

// Keep key enumeration out of the web server's Redis privileges. An
// operator pipes the existing account keys into this one-time migration.
func (s *store) indexMembers(r io.Reader) error {
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		name, ok := strings.CutPrefix(scan.Text(), s.prefix+"u:")
		if !ok || !username.MatchString(name) {
			return errors.New("invalid account key")
		}
		if _, err := s.run(indexMember, name); err != nil {
			return err
		}
	}
	return scan.Err()
}

// Offline only. The restore tool authenticates the journal before starting
// an isolated Redis. A stale or divergent history must never replace a
// more recent reservation list present in the snapshot.
func (s *store) replayRetirements(r io.Reader) error {
	scan := bufio.NewScanner(r)
	if !scan.Scan() || scan.Text() != s.sign("retirement-site", "", "") {
		return errors.New("journal belongs to a different site")
	}
	current, err := redis.Strings(s.do("ZRANGE", s.prefix+"retired", 0, -1))
	if err != nil {
		return err
	}
	var ids []string
	seen := map[string]bool{}
	for scan.Scan() {
		id := scan.Text()
		if len(id) != 43 || seen[id] || len(ids) < len(current) && id != current[len(ids)] {
			return errors.New("invalid or divergent retirement journal")
		}
		ids = append(ids, id)
		seen[id] = true
	}
	if err := scan.Err(); err != nil {
		return err
	}
	if len(ids) < len(current) {
		return errors.New("stale retirement journal")
	}
	// Match even a snapshot taken before the member index existed.
	names := map[string]string{}
	var cursor int64
	for {
		rows, err := redis.Values(s.do("SCAN", cursor, "MATCH", s.prefix+"u:*", "COUNT", 128))
		if err != nil {
			return err
		}
		var keys []string
		if _, err := redis.Scan(rows, &cursor, &keys); err != nil {
			return err
		}
		for _, key := range keys {
			name := strings.TrimPrefix(key, s.prefix+"u:")
			if !username.MatchString(name) {
				return errors.New("invalid member in snapshot")
			}
			if _, err := s.run(indexMember, name); err != nil {
				return err
			}
			if id := s.retiredID(name); seen[id] {
				names[id] = name
			}
		}
		if cursor == 0 {
			break
		}
	}
	// Retirement can refund holds and redact transfers in other ledgers.
	if err := s.upgrade(ledgerUpgrade); err != nil {
		return err
	}
	now := time.Now().Unix()
	for i, id := range ids {
		if i < len(current) {
			if names[id] != "" {
				return errors.New("retired account is still active")
			}
			continue
		}
		if name := names[id]; name != "" {
			u, err := s.lookup(name)
			if err != nil {
				return err
			}
			if err = s.retireAccount(u, now, ""); err != nil {
				return err
			}
		} else if _, err = s.do("ZADD", s.prefix+"retired", i+1, id); err != nil {
			return err
		}
	}
	for {
		if err := s.finishModeration(); err != nil {
			return err
		}
		more, err := s.eraseStep(now)
		if err != nil {
			return err
		}
		if more {
			continue
		}
		n, err := redis.Int(s.do("ZCARD", s.prefix+"erasing"))
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		merging, err := redis.Int(s.do("ZCARD", s.prefix+"merges"))
		if err != nil {
			return err
		}
		if merging == 0 {
			return fmt.Errorf("%d unfinished deletions", n)
		}
	}
	return nil
}
