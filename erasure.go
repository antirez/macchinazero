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
	retire        = calendarScript("retire", 1, "ledger", "founding_team", "holds", "revoke")
	erase         = calendarScript("erase", 0, "authority", "ballots", "revoke")
	eraseItem     = script("erase_item", "front", "inbox", "detach")
	replayComment = script("replay_comment", "front", "inbox", "detach")
	indexMember   = script("member_index")
)

// Domain-separated markers keep the signed recovery journal compatible with
// existing backups. Individual byline removals never include an account ID.
func (s *store) deletedCommentID(id, at int64) string {
	return s.sign("delete-comment", num(id), num(at))
}
func (s *store) detachedID(id, at int64) string { return s.sign("detach", num(id), num(at)) }
func (s *store) extendedID(name string) string  { return s.sign("earlier-comments-v1", "", name) }
func (s *store) retiredID(name string) string   { return s.sign("retired", "", name) }

func (q *request) deletionOwner() string {
	return q.CSRF + "." + q.viewer() + "." + q.User.generation() + "." + num(q.User.Serial) + "." + q.User.CommentChoice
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
	return s.retireWithScope(u, now, receipt, u.CoversEarlier())
}

func (s *store) retireWithScope(u *account, now int64, receipt string, extended bool) error {
	scope, marker := "current", ""
	if extended {
		scope, marker = "all", s.extendedID(u.Name)
	}
	_, err := s.run(retire, "retire", now, u.Name, u.keyHash, u.Serial, s.retiredID(u.Name), receipt, u.CommentChoice, scope, marker)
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
	result, err = s.run(eraseItem, name, id, strings.Join(terms(it.Title), " "), now, anonymousAuthor())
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
	if err := s.upgrade(ledgerUpgrade); err != nil {
		return err
	}
	// Replay deletions and byline removals before retirement, including an earlier comment
	// detached individually before its author closed the account. Match the
	// publication time too, in case an old backup reused a numeric ID.
	if len(ids) > len(current) {
		if err := s.restoreComments(ids[len(current):]); err != nil {
			return err
		}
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
			if err = s.retireWithScope(u, now, "", seen[s.extendedID(name)]); err != nil {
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
			// A replay may have queued more shard purges than one batch.
			pending, err := redis.Bool(s.do("EXISTS", s.prefix+"purge"))
			if err != nil {
				return err
			}
			if pending {
				continue
			}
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

// Offline only. Check publication timestamps in batches so an account
// closure and an individual removal can share the same opaque journal.
func (s *store) restoreComments(markers []string) error {
	wanted := make(map[string]bool, len(markers))
	for _, m := range markers {
		wanted[m] = true
	}
	last, err := redis.Int64(s.do("GET", s.prefix+"seq"))
	if err == redis.ErrNil {
		return nil
	}
	if err != nil {
		return err
	}
	c := s.primary.Get()
	defer c.Close()
	for base := int64(1); base <= last; base += 128 {
		end := min(base+127, last)
		for id := base; id <= end; id++ {
			if err := c.Send("HGET", s.prefix+"i:"+num(id), "time"); err != nil {
				return err
			}
		}
		if err := c.Flush(); err != nil {
			return err
		}
		type removal struct {
			id     int64
			action string
		}
		var matches []removal
		for id := base; id <= end; id++ {
			at, err := redis.Int64(c.Receive())
			if err == redis.ErrNil {
				continue
			}
			if err != nil {
				return err
			}
			action := ""
			if wanted[s.deletedCommentID(id, at)] {
				action = "delete"
			} else if wanted[s.detachedID(id, at)] {
				action = "detach"
			}
			if action != "" {
				matches = append(matches, removal{id, action})
			}
		}
		for _, match := range matches {
			if _, err := replayComment.Do(c, s.prefix, match.id, anonymousAuthor(), match.action); err != nil {
				return err
			}
		}
	}
	return nil
}
