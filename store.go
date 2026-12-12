package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gomodule/redigo/redis"
)

// All mutable state lives on the primary. Only immutable content is partitioned,
// by the ID of the root story. A new range never splits an existing thread.
type store struct {
	prefix  string
	primary *redis.Pool
	shards  []*shard
	secret  []byte
}

type shard struct {
	first         int64
	pool          *redis.Pool
	get, set, del string
}

func pool(endpoint string) *redis.Pool {
	return &redis.Pool{
		// One connection per admitted request, plus room for maintenance,
		// moderation and the Telegram workers. Keep exhaustion fail-fast.
		MaxIdle: 16, MaxActive: requestLimit + 8, IdleTimeout: time.Minute,
		Dial: func() (redis.Conn, error) {
			options := []redis.DialOption{
				redis.DialConnectTimeout(2 * time.Second),
				redis.DialWriteTimeout(2 * time.Second),
				redis.DialReadTimeout(2 * time.Second),
			}
			if strings.HasPrefix(endpoint, "/") {
				return redis.Dial("unix", endpoint, options...)
			}
			return redis.DialURL(endpoint, options...)
		},
	}
}

// Pin the format on first use. A Redis upgrade must not make hash-backed
// content disappear because the server now supports Arrays.
func (s *store) addShard(first int64, endpoint string) error {
	d := &shard{first: first, pool: pool(endpoint)}
	c := d.pool.Get()
	defer c.Close()
	if _, err := c.Do("PING"); err != nil {
		d.pool.Close()
		return fmt.Errorf("cannot reach Redis for range %d", first)
	}
	format := "hash"
	info, err := redis.Values(c.Do("COMMAND", "INFO", "ARSET"))
	if err == nil && len(info) == 1 && info[0] != nil {
		format = "array"
	}
	key := s.prefix + "format"
	if _, err := c.Do("SET", key, format, "NX"); err != nil {
		return err
	}
	stored, err := redis.String(c.Do("GET", key))
	if err != nil {
		return err
	}
	switch stored {
	case "array":
		if format != "array" {
			return errors.New("Redis Array support is required for this data set")
		}
		d.get, d.set, d.del = "ARGET", "ARSET", "ARDEL"
	case "hash":
		d.get, d.set, d.del = "HGET", "HSET", "HDEL"
	default:
		return errors.New("unknown Redis content format")
	}
	s.shards = append(s.shards, d)
	return nil
}

func openStore(prefix, endpoint, ranges string) (*store, error) {
	s := &store{prefix: prefix}
	if err := s.addShard(1, endpoint); err != nil {
		return nil, err
	}
	s.primary = s.shards[0].pool
	if ranges != "" {
		for _, spec := range strings.Split(ranges, ";") {
			start, addr, ok := strings.Cut(spec, "=")
			n, err := strconv.ParseInt(start, 10, 64)
			if !ok || err != nil || n <= s.shards[len(s.shards)-1].first || addr == "" {
				return nil, errors.New("MZ_RANGES expects increasing first-id=redis-url pairs separated by semicolons")
			}
			if err := s.addShard(n, addr); err != nil {
				return nil, err
			}
		}
	}
	c := s.primary.Get()
	defer c.Close()
	if _, err := c.Do("SET", prefix+"secret", token(), "NX"); err != nil {
		return nil, err
	}
	secret, err := redis.Bytes(c.Do("GET", prefix+"secret"))
	if err != nil || len(secret) != 43 {
		return nil, errors.New("missing server secret")
	}
	s.secret = secret
	return s, nil
}

func (s *store) close() {
	for _, d := range s.shards {
		d.pool.Close()
	}
}

func (s *store) do(cmd string, args ...any) (any, error) {
	c := s.primary.Get()
	defer c.Close()
	return c.Do(cmd, args...)
}

func luaSource(name string) string {
	src, err := files.ReadFile("scripts/" + name + ".lua")
	if err != nil {
		panic(err)
	}
	return string(src)
}

// Include shared helpers in the script that owns each atomic mutation.
func script(name string, helpers ...string) *redis.Script {
	var src strings.Builder
	for _, helper := range helpers {
		switch helper {
		case "front":
			fmt.Fprintf(&src, "local frontSize, feedLimit = %d, %d\n", feedSize, rssLimit)
		case "holds":
			fmt.Fprintf(&src, "local proposalLifetime = %d\n", proposalLifetime)
		case "ledger":
			fmt.Fprintf(&src, "local ledgerLimit = %d\n", ledgerLimit)
		}
		src.WriteString(luaSource(helper))
		src.WriteByte('\n')
	}
	src.WriteString(luaSource(name))
	return redis.NewScript(0, src.String())
}

// Script results are either a value or a user-facing refusal prefixed with !.
// Transport and Redis errors must never be treated as business rule failures.
func (s *store) run(sc *redis.Script, args ...any) (string, error) {
	c := s.primary.Get()
	defer c.Close()
	result, err := redis.String(sc.Do(c, append([]any{s.prefix}, args...)...))
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(result, "!") {
		return "", bad(result[1:])
	}
	return result, nil
}

// Each upgrade persists its cursor atomically with the batch it processes.
func (s *store) upgrade(sc *redis.Script, args ...any) error {
	for {
		cursor, err := s.run(sc, args...)
		if err != nil || cursor == "done" {
			return err
		}
	}
}

type content struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	Text  string `json:"text,omitempty"`
}

type item struct {
	content
	ID, Root, Parent            int64
	BodyRoot, Into              int64
	Author, Sub, Status, Review string
	Avatar                      string
	Time, Seq, Version          int64
	TopAt                       int64
	replacement                 string
	editedText, editedURL       *string
	HasComments                 bool
	Score, Count                int
	Vote, Reaction              string
	VoteCost                    int64
	Saved, Undo                 bool
	Reported, Mod               bool
	Unread                      bool
	Reports                     int
	ReportCounts                []string
	Love, Fun, Insightful, WTF  int
	rank                        float64 // Only used while rendering a thread.
	Children                    []*item
	Next                        int64
	Source, InReplyTo           *item
}

func (it *item) Story() bool     { return it.ID == it.Root }
func (it *item) Anonymous() bool { return strings.HasPrefix(it.Author, "ghost-") }

func (it *item) DownvoteCost() int {
	if it.Story() {
		return 3
	}
	return 2
}

func (it *item) Link() string {
	if it.Story() {
		return "/item/" + num(it.ID)
	}
	return "/item/" + num(it.Root) + "?focus=" + num(it.ID) + "#c" + num(it.ID)
}

func num(n int64) string    { return strconv.FormatInt(n, 10) }
func number(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

func (s *store) location(it *item) (*shard, string, int64) {
	root := it.BodyRoot
	if root == 0 {
		root = it.Root
	}
	d := s.shards[0]
	for _, candidate := range s.shards[1:] {
		if root < candidate.first {
			break
		}
		d = candidate
	}
	return d, s.prefix + "body:" + num(it.ID/4096), it.ID % 4096
}

// Allocate before storing content. Only the publish script makes a body
// reachable or debits a user. An ambiguous timeout may leave an orphan;
// deleting on a timeout could instead destroy a successfully committed post.
func (s *store) insert(it *item, user, duplicate, voucher string, now int64) (string, error) {
	id, err := redis.Int64(s.do("INCR", s.prefix+"seq"))
	if err != nil {
		return "", err
	}
	it.ID = id
	if it.Root != 0 && it.Root >= id {
		return "", bad("Unknown discussion.")
	}
	if it.Root == 0 {
		it.Root = id
	}
	d, key, slot := s.location(it)
	body, err := json.Marshal(it.content)
	if err != nil {
		return "", err
	}
	c := d.pool.Get()
	_, err = c.Do(d.set, key, slot, body)
	c.Close()
	if err != nil {
		return "", err
	}
	result, err := s.run(publish, "submit", now, user, id, it.Root, it.Parent, it.Sub,
		duplicate, voucher, it.Author, strings.Join(terms(it.Title), " "))
	var refusal *problem
	if errors.As(err, &refusal) {
		c = d.pool.Get()
		defer c.Close()
		if _, e := c.Do(d.del, key, slot); e != nil {
			return "", e
		}
	}
	return result, err
}

// Keep request cost proportional to one page, with one pipeline per database.
func (s *store) items(ids []int64, viewer string) ([]*item, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out, err := s.metadata(ids, viewer)
	if err != nil {
		return nil, err
	}
	if err := s.checkContext(out); err != nil {
		return nil, err
	}
	groups := make(map[*shard][]*item)
	for _, it := range out {
		if it.Status != "live" {
			continue
		}
		d, _, _ := s.location(it)
		groups[d] = append(groups[d], it)
	}
	for d, group := range groups {
		if err := s.loadBodies(d, group); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Stale references can remain in bookmarks and other members' profiles.
// Check each distinct thread once before fetching any reply bodies.
// Read current badges and drawings once per visible author in this pipeline.
func (s *store) checkContext(items []*item) error {
	var authors []string
	mods := make(map[string]bool)
	type byline struct{ name, sub string }
	var bylines []byline
	local := make(map[byline]bool)
	avatars := make(map[string]string)
	absent := make(map[string]bool)
	var ids []int64
	live := make(map[int64]bool)
	for _, it := range items {
		if it.Status == "live" && !it.Anonymous() {
			if _, seen := mods[it.Author]; !seen {
				mods[it.Author] = false
				authors = append(authors, it.Author)
			}
			b := byline{it.Author, it.Sub}
			if _, seen := local[b]; !seen {
				local[b] = false
				bylines = append(bylines, b)
			}
		}
		if _, seen := live[it.Root]; !it.Story() && !seen {
			live[it.Root] = false
			ids = append(ids, it.Root)
		}
	}
	if len(ids) == 0 && len(authors) == 0 {
		return nil
	}
	c := s.primary.Get()
	defer c.Close()
	for _, id := range ids {
		if err := c.Send("HGET", s.prefix+"i:"+num(id), "status"); err != nil {
			return err
		}
	}
	for _, name := range authors {
		for _, field := range []string{"mod", "founder", "avatar", "created"} {
			if err := c.Send("HGET", s.prefix+"u:"+name, field); err != nil {
				return err
			}
		}
	}
	for _, b := range bylines {
		if err := c.Send("HEXISTS", s.prefix+"u:"+b.name, "mod:"+b.sub); err != nil {
			return err
		}
	}
	if err := c.Flush(); err != nil {
		return err
	}
	for _, id := range ids {
		status, err := redis.String(c.Receive())
		if err != nil && err != redis.ErrNil {
			return err
		}
		live[id] = status == "live" || status == "discussion"
	}
	for _, name := range authors {
		role, err := redis.String(c.Receive())
		if err != nil && err != redis.ErrNil {
			return err
		}
		founder, err := redis.String(c.Receive())
		if err != nil && err != redis.ErrNil {
			return err
		}
		mods[name] = role == "1" && founder == "1"
		avatars[name], err = redis.String(c.Receive())
		if err != nil && err != redis.ErrNil {
			return err
		}
		_, err = redis.String(c.Receive())
		absent[name] = err == redis.ErrNil
		if err != nil && err != redis.ErrNil {
			return err
		}
	}
	for _, b := range bylines {
		hasRole, err := redis.Bool(c.Receive())
		if err != nil {
			return err
		}
		local[b] = hasRole
	}
	for _, it := range items {
		it.Mod = mods[it.Author] || local[byline{it.Author, it.Sub}]
		it.Avatar = avatars[it.Author]
		// Hide personal content as soon as the account is revoked, even while
		// a cleanup worker is waiting for a body shard to return.
		if absent[it.Author] && it.Status == "live" {
			it.Author, it.Status = "", "deleted"
			if it.Story() && it.HasComments {
				it.Status, it.Title = "discussion", "Discussion of a deleted story"
			}
		}
		if !it.Story() && !live[it.Root] {
			it.Status = "hidden"
		}
	}
	return nil
}

func (s *store) metadata(ids []int64, viewer string) ([]*item, error) {
	c := s.primary.Get()
	defer c.Close()
	for _, id := range ids {
		key := s.prefix + "i:" + num(id)
		if err := c.Send("HGETALL", key); err != nil {
			return nil, err
		}
		if viewer != "" {
			if err := c.Send("HGET", key+":votes", viewer); err != nil {
				return nil, err
			}
			if err := c.Send("HGET", key+":reactions", viewer); err != nil {
				return nil, err
			}
			if err := c.Send("ZSCORE", s.prefix+"saved:"+viewer, id); err != nil {
				return nil, err
			}
			for _, prefix := range []string{"reports:", "reported-version:"} {
				if err := c.Send("SISMEMBER", s.prefix+prefix+num(id), viewer); err != nil {
					return nil, err
				}
			}
			if err := c.Send("ZSCORE", s.prefix+"alerts:"+viewer, id); err != nil {
				return nil, err
			}
		}
	}
	if err := c.Flush(); err != nil {
		return nil, err
	}
	out := make([]*item, 0, len(ids))
	for _, id := range ids {
		m, err := redis.StringMap(c.Receive())
		if err != nil {
			return nil, err
		}
		if len(m) == 0 {
			return nil, missing()
		}
		it := &item{ID: id, Root: number(m["root"]), Parent: number(m["parent"]),
			BodyRoot: number(m["bodyroot"]), Into: number(m["into"]),
			Author: m["author"], Sub: m["sub"], Status: m["status"], Seq: number(m["seq"]), Time: number(m["time"]),
			Review: m["review"], Reports: int(number(m["reports"])), Score: int(number(m["score"])), Count: int(number(m["count"]))}
		// The first reply creates count. Hiding or deleting the last
		// visible comment leaves it at zero and the thread intact.
		it.HasComments = m["count"] != ""
		it.Version, it.replacement = number(m["version"]), m["replacement"]
		if text, ok := m["story_text"]; ok {
			it.editedText = &text // An empty string explicitly clears the original.
		}
		if link, ok := m["story_url"]; ok {
			it.editedURL = &link
		}
		if it.Status == "discussion" {
			it.Title = "Discussion of a deleted story"
		}
		if it.Status == "deleted" {
			// Only Redis needs the former author to clean up reply alerts.
			it.Author = ""
		}
		if it.Story() {
			it.TopAt = number(m["rss:"+it.topFeed()])
		} else {
			it.Love, it.Fun = int(number(m["love"])), int(number(m["fun"]))
			it.Insightful, it.WTF = int(number(m["insightful"])), int(number(m["wtf"]))
		}
		if viewer != "" {
			var fields [3]string
			for i := range fields {
				fields[i], err = redis.String(c.Receive())
				if err != nil && err != redis.ErrNil {
					return nil, err
				}
			}
			v, details, _ := strings.Cut(fields[0], ":")
			stamp, price, priced := strings.Cut(details, ":")
			paid, state, _ := strings.Cut(price, ":")
			if state == "pending" {
				// Only the voter sees their provisional score.
				if v == "up" {
					it.Score++
				} else {
					it.Score--
				}
			}
			it.Vote, it.Saved = v, fields[2] != ""
			it.VoteCost = number(paid)
			if v != "" && !priced {
				it.VoteCost = 2 // Votes recorded before story downvotes cost 3.
			}
			if !it.Story() {
				it.Reaction = fields[1]
			}
			it.Undo = v != "" && state != "settled" && time.Now().Unix() < number(stamp)+60
			pending, err := redis.Bool(c.Receive())
			if err != nil {
				return nil, err
			}
			reported, err := redis.Bool(c.Receive())
			if err != nil {
				return nil, err
			}
			it.Reported = pending || reported
			alert, err := c.Receive()
			it.Unread = alert != nil
			if err != nil {
				return nil, err
			}
		}
		out = append(out, it)
	}
	return out, nil
}

func (s *store) loadBodies(d *shard, items []*item) error {
	c := d.pool.Get()
	defer c.Close()
	for _, it := range items {
		_, key, slot := s.location(it)
		if err := c.Send(d.get, key, slot); err != nil {
			return err
		}
	}
	if err := c.Flush(); err != nil {
		return err
	}
	for _, it := range items {
		data, err := redis.Bytes(c.Receive())
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &it.content); err != nil {
			return err
		}
		// Apply the latest edits from the primary over the immutable body.
		// Old title-only edits have no story_text or story_url field.
		if it.editedText != nil {
			it.Text = *it.editedText
		}
		if it.editedURL != nil {
			it.URL = *it.editedURL
		}
		if it.replacement != "" {
			if it.Story() {
				it.Title = it.replacement
			} else {
				it.Text = it.replacement
			}
		}
	}
	return nil
}

func (s *store) get(id int64, viewer string) (*item, error) {
	items, err := s.items([]int64{id}, viewer)
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

// Index a bounded set of title words, not arbitrary comment text. Fold the
// accented vowels common in Italian for searches from non-Italian keyboards.
func terms(title string) []string {
	fold := strings.NewReplacer("à", "a", "è", "e", "é", "e", "ì", "i", "ò", "o", "ù", "u")
	words := strings.FieldsFunc(fold.Replace(strings.ToLower(title)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var out []string
	for _, w := range words {
		if len(w) >= 2 && len(w) <= 48 {
			out = append(out, w)
		}
		if len(out) == 16 {
			break
		}
	}
	return out
}
