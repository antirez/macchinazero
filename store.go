package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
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
	zone    atomic.Pointer[time.Location]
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
	switch name {
	case "cards", "publish", "vote", "moderate", "community", "account", "moderators", "founder_vote", "description", "miniere", "mine_chat", "chat_access", "chat_vote", "chat_charge":
		src.WriteString(luaSource("restrictions"))
		src.WriteByte('\n')
	}
	switch name {
	case "account", "founder_vote", "founder_upgrade", "community":
		fmt.Fprintf(&src, "local founderLimit = %d\n", founderLimit)
	case "moderate":
		fmt.Fprintf(&src, "local deleteWindow = %d\n", deleteWindow)
	case "chat_charge":
		fmt.Fprintf(&src, "local chatPassCost = %d\n", chatPassCost)
	case "story_subscription":
		fmt.Fprintf(&src, "local subscriptionLimit = %d\n", storySubscriptionLimit)
	}
	for _, helper := range helpers {
		switch helper {
		case "front":
			fmt.Fprintf(&src, "local frontSize, feedLimit, directoryLifetime = %d, %d, %d\n", feedSize, rssLimit, directoryLifetime)
		case "community_links":
			fmt.Fprintf(&src, "local proposalLifetime = %d\n", proposalLifetime)
		case "holds":
			fmt.Fprintf(&src, "local proposalLifetime, directoryLifetime = %d, %d\n", proposalLifetime, directoryLifetime)
		case "earnings":
			fmt.Fprintf(&src, "local dailyLimit = %d\n", dailyEarningLimit)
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
	data := append([]any{s.prefix}, args...)
	var result string
	var err error
	if index, ok := calendarScripts[sc]; ok {
		now, ok := args[index].(int64)
		if !ok {
			return "", fmt.Errorf("missing calendar timestamp")
		}
		result, err = s.runCalendar(c, sc, data, now)
	} else {
		result, err = redis.String(sc.Do(c, data...))
	}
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
	HideRevision                int64
	archive                     bool
	TopAt                       int64
	OffTop                      bool
	mentions                    string
	smart                       map[string]smartLink
	communityTags               map[string]bool
	replacement                 string
	editedText                  *string
	article                     bool
	storyPaid                   int
	reviewed                    string // Original ID and version for a confirmed separate story.
	HasComments                 bool
	Score, Count                int
	Vote, Reaction              string
	VoteCost                    int64
	pendingVote                 bool
	Saved, Undo                 bool
	Reported, Mod               bool
	Unread                      bool
	Reports                     int
	ReportCounts                []string
	Love, Fun, Insightful       int
	Thanks, WTF, Sad            int
	rank                        float64 // Only used while rendering a thread.
	Children                    []*item
	descendants                 int // Rendered replies, including nested branches.
	ParentAuthor                string
	Next                        int64
	Source                      *item
	DirectReplies               int
}

func (it *item) Story() bool         { return it.ID == it.Root }
func (it *item) HiddenComment() bool { return !it.Story() && it.Status == "removed" }
func (it *item) Anonymous() bool     { return strings.HasPrefix(it.Author, "ghost-") }

// Keep the stored marker and avatar seed stable for old and new posts.
func (it *item) Byline() string {
	if suffix, ok := strings.CutPrefix(it.Author, "ghost-"); ok {
		return "anonymous-" + suffix
	}
	return it.Author
}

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
	return "/item/" + num(it.Root) + commentFragment(it.ID)
}

func num(n int64) string    { return strconv.FormatInt(n, 10) }
func number(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

const bodyBucketSize = 4096

func (s *store) bodyShard(it *item) *shard {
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
	return d
}

func (s *store) location(it *item) (*shard, string, int64) {
	return s.bodyShard(it), s.prefix + "body:" + num(it.ID/bodyBucketSize), it.ID % bodyBucketSize
}

// Only an old, unscoped reservation needs a read of the immutable URL.
// The first call then makes no changes. On retry Redis checks the current
// community index again, so a concurrent publication always takes priority.
func (s *store) runPublish(link, hash string, args ...any) (string, error) {
	if hash == "" {
		return s.run(publish, args...)
	}
	legacy := legacyLinkKey(link)
	result, err := s.run(publish, append(args, legacy, "")...)
	id, verify := strings.CutPrefix(result, "verify:")
	if err != nil || !verify {
		return result, err
	}
	original, err := s.get(number(id), "")
	if err != nil {
		return "", err
	}
	if original.Status == "live" {
		if key, err := linkKey(original.URL); err != nil || key != hash {
			legacy = ""
		}
	}
	return s.run(publish, append(args, legacy, id)...)
}

func (s *store) insert(it *item, user, duplicate, voucher string, now int64) (string, error) {
	return s.insertOnce(it, user, duplicate, voucher, now, "")
}

// Allocate before storing content. Only the publish script makes a body
// reachable or debits a user. An ambiguous timeout may leave an orphan;
// deleting on a timeout could instead destroy a successfully committed post.
func (s *store) insertOnce(it *item, user, duplicate, voucher string, now int64, receipt string) (string, error) {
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
	data := it.content
	var article string
	var price int
	if it.Story() {
		data.Text, article, price = splitStory(data.Text)
		if price == 0 || data.URL != "" && price > baseStoryPrice {
			return "", bad("Story text is too long.")
		}
	}
	mentions, communityTags, err := mentionCandidates(it.Text, it.Story())
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	c := d.pool.Get()
	_, err = c.Do(d.set, key, slot, body)
	c.Close()
	if err != nil {
		return "", err
	}
	result, err := s.runPublish(it.URL, duplicate, "submit", now, user, id, it.Root, it.Parent, it.Sub,
		duplicate, voucher, it.Author, strings.Join(terms(it.Title), " "), price, article, storyDomain(it.URL), it.reviewed, mentions, communityTags, receipt)
	if remaining, ok := strings.CutPrefix(result, "cooldown:"); ok && err == nil {
		result, err = "", postCooldown(number(remaining))
	}
	var refusal *problem
	// No new item was committed on refusal, duplicate redirect or retry.
	if errors.As(err, &refusal) || strings.HasPrefix(result, "duplicate:") || strings.HasPrefix(result, "published:") {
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
			// A placeholder shows everyone the settled score, even if the
			// author deleted their account while a vote was pending.
			it.Vote, it.VoteCost, it.Undo = "", 0, false
			continue
		}
		if it.pendingVote {
			if it.Vote == "up" {
				it.Score++
			} else {
				it.Score--
			}
		}
		d := s.bodyShard(it)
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
	type byline struct{ name, sub string }
	type profile struct {
		avatar, scope string
		mod, absent   bool
	}
	var authors []byline
	profiles := make(map[byline]profile)
	var ids []int64
	live := make(map[int64]bool)
	for _, it := range items {
		if it.Status == "live" && !it.Anonymous() {
			b := byline{it.Author, it.Sub}
			if _, seen := profiles[b]; !seen {
				profiles[b] = profile{}
				authors = append(authors, b)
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
	for _, b := range authors {
		if err := c.Send("HMGET", s.prefix+"u:"+b.name, "mod", "founder", "avatar", "created", "mod:"+b.sub, "mod:"); err != nil {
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
	for _, b := range authors {
		fields, err := redis.Values(c.Receive())
		if err != nil {
			return err
		}
		var role, founder, art string
		if _, err := redis.Scan(fields, &role, &founder, &art); err != nil {
			return err
		}
		profiles[b] = profile{avatar: art, absent: fields[3] == nil,
			mod: role == "1" && founder == "1" || fields[4] != nil || fields[5] != nil}
	}
	// A revoked member can have live posts while cleanup is running.
	// Only check the job for missing authors, after draining the pipeline.
	for _, b := range authors {
		pr := profiles[b]
		if pr.absent {
			scope, err := redis.String(c.Do("HGET", s.prefix+"erase:"+b.name, "comments"))
			if err != nil && err != redis.ErrNil {
				return err
			}
			pr.scope = scope
			profiles[b] = pr
		}
	}
	for _, it := range items {
		author := profiles[byline{it.Author, it.Sub}]
		it.Mod, it.Avatar = author.mod, author.avatar
		retain := author.scope == "posts" || author.scope == "stories" && (it.Story() || it.archive)
		if retain && it.Status == "live" {
			it.Author = s.retiredAuthor(it.ID, it.Time)
		} else if author.absent && it.Status == "live" {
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
	if len(ids) == 0 {
		return nil, nil
	}
	c := s.primary.Get()
	defer c.Close()
	// Bookmarks and unread replies each live in a single sorted set per
	// reader. Fetch membership for the whole batch alongside the item hashes.
	if viewer != "" {
		args := make([]any, len(ids)+1)
		for i, id := range ids {
			args[i+1] = id
		}
		for _, set := range []string{"saved:", "alerts:"} {
			args[0] = s.prefix + set + viewer
			if err := c.Send("ZMSCORE", args...); err != nil {
				return nil, err
			}
		}
	}
	for _, id := range ids {
		n := num(id)
		key := s.prefix + "i:" + n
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
			for _, prefix := range []string{"reports:", "reported-version:"} {
				if err := c.Send("SISMEMBER", s.prefix+prefix+n, viewer); err != nil {
					return nil, err
				}
			}
		}
	}
	// One deadline covers this bounded pipeline. Do("") returns command
	// errors as elements, so check them before treating nil as absence.
	replies, err := redis.Values(c.Do(""))
	if err != nil {
		return nil, err
	}
	for _, v := range replies {
		if e, ok := v.(redis.Error); ok {
			return nil, e
		}
	}
	var saved, unread []any
	if viewer != "" {
		saved, unread = replies[0].([]any), replies[1].([]any)
		replies = replies[2:]
	}
	out := make([]*item, len(ids))
	for i, id := range ids {
		fields := replies[0].([]any)
		replies = replies[1:]
		if len(fields) == 0 {
			return nil, missing()
		}
		it := &item{ID: id}
		it.readFields(fields)
		if viewer != "" {
			it.Saved, it.Unread = saved[i] != nil, unread[i] != nil
			var vote, reaction string
			var pending, reported bool
			replies, err = redis.Scan(replies, &vote, &reaction, &pending, &reported)
			if err != nil {
				return nil, err
			}
			it.Reported = pending || reported
			if !it.Story() {
				it.Reaction = reaction
			}
			if vote != "" {
				it.readVote(vote)
			}
		}
		out[i] = it
	}
	return out, nil
}

func (it *item) readVote(vote string) {
	v, details, _ := strings.Cut(vote, ":")
	stamp, price, priced := strings.Cut(details, ":")
	paid, state, _ := strings.Cut(price, ":")
	it.pendingVote = state == "pending"
	it.Vote, it.VoteCost = v, number(paid)
	if v != "" && !priced {
		it.VoteCost = 2 // Votes recorded before story downvotes cost 3.
	}
	it.Undo = v != "" && state != "settled" && time.Now().Unix() < number(stamp)+60
}

// HGETALL returns alternating bulk strings. Dispatch on the field bytes
// directly instead of constructing and looking up a map per comment.
func (it *item) readFields(fields []any) {
	for i := 0; i < len(fields); i += 2 {
		value := fields[i+1].([]byte)
		switch string(fields[i].([]byte)) {
		case "root":
			it.Root = number(string(value))
		case "parent":
			it.Parent = number(string(value))
		case "bodyroot":
			it.BodyRoot = number(string(value))
		case "into":
			it.Into = number(string(value))
		case "archive":
			it.archive = string(value) == "1"
		case "author":
			it.Author = string(value)
		case "sub":
			it.Sub = string(value)
		case "status":
			it.Status = string(value)
		case "seq":
			it.Seq = number(string(value))
		case "time":
			it.Time = number(string(value))
		case "review":
			it.Review = string(value)
		case "reports":
			it.Reports = int(number(string(value)))
		case "score":
			it.Score = int(number(string(value)))
		case "love":
			it.Love = int(number(string(value)))
		case "fun":
			it.Fun = int(number(string(value)))
		case "insightful":
			it.Insightful = int(number(string(value)))
		case "thanks":
			it.Thanks = int(number(string(value)))
		case "wtf":
			it.WTF = int(number(string(value)))
		case "sad":
			it.Sad = int(number(string(value)))
		case "hide_revision":
			it.HideRevision = number(string(value))
		case "version":
			it.Version = number(string(value))
		case "smart_links":
			_ = json.Unmarshal(value, &it.smart)
		case "community_tags":
			it.communityTags = make(map[string]bool)
			for _, name := range strings.Fields(string(value)) {
				it.communityTags[name] = true
			}
		case "mentions":
			it.mentions = string(value)
		case "replacement":
			it.replacement = string(value)
		case "count":
			// A count of zero still records that a discussion existed.
			it.HasComments = len(value) != 0
			it.Count = int(number(string(value)))
		case "article":
			it.article = true
		case "story_paid":
			it.storyPaid = int(number(string(value)))
		case "story_text":
			text := string(value)
			it.editedText = &text // Even an empty string overrides the original.
		case "off_top":
			it.OffTop = len(value) != 0
		}
	}
	if it.Status == "discussion" {
		it.Title = "Discussion of a deleted story"
	}
	if it.Status == "deleted" {
		it.Author = ""
	}
	if it.Story() {
		// Redis hashes have no field order. The feed depends on sub.
		key := "rss:" + it.topFeed()
		for i := 0; i < len(fields); i += 2 {
			if string(fields[i].([]byte)) == key {
				it.TopAt = number(string(fields[i+1].([]byte)))
				break
			}
		}
	}
}

func (s *store) loadBodies(d *shard, items []*item) error {
	c := d.pool.Get()
	defer c.Close()
	// Consecutive IDs usually share a hash. Keep runs in request order
	// so replies can be consumed without another index or a sort.
	args := make([]any, 1, len(items)+1)
	for rest := items; len(rest) > 0; {
		bucket := rest[0].ID / bodyBucketSize
		_, key, slot := s.location(rest[0])
		rest = rest[1:]
		if d.get != "HGET" {
			if err := c.Send(d.get, key, slot); err != nil {
				return err
			}
			continue
		}
		args[0] = key
		args = append(args[:1], slot)
		for len(rest) > 0 && rest[0].ID/bodyBucketSize == bucket {
			args = append(args, rest[0].ID%bodyBucketSize)
			rest = rest[1:]
		}
		if err := c.Send("HMGET", args...); err != nil {
			return err
		}
	}
	if err := c.Flush(); err != nil {
		return err
	}
	var run []any
	for _, it := range items {
		var data []byte
		var err error
		if d.get == "HGET" {
			if len(run) == 0 {
				run, err = redis.Values(c.Receive())
				if err != nil {
					return err
				}
			}
			data, err = redis.Bytes(run[0], nil)
			run = run[1:]
		} else {
			data, err = redis.Bytes(c.Receive())
		}
		// After a byline removal an edited comment has only its latest
		// text. This also covers a moderator restoring a hidden comment.
		if err == redis.ErrNil && !it.Story() && it.Anonymous() && it.replacement != "" {
			it.Text = it.replacement
			continue
		}
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &it.content); err != nil {
			return err
		}
		// Apply the latest edits from the primary over the immutable body.
		// Old title-only edits have no story_text field.
		if it.editedText != nil {
			it.Text = *it.editedText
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
	return items[0], s.loadArticle(items[0])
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
