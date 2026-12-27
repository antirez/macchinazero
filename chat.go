package main

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

// Production keeps the transcript and presence on a private, memory-only Redis.
// The news index, accounting, votes and bans use the site database.
type chatRoom struct {
	pool   *redis.Pool
	filter *chatFilter
	active atomic.Bool
}

func (a *app) ChatEnabled() bool { return a.room != nil }

const chatPassCost = 1
const chatIncludedChars = 480

var (
	chatAccessScript = script("chat_access")
	chatVoteScript   = script("chat_vote", "ledger")
	chatChargeScript = script("chat_charge", "ledger")
	chatNonce        = regexp.MustCompile(`^[a-f0-9]{32}$`)
	chatScript       = script("chat")
	chatID           = regexp.MustCompile(`^[0-9]{1,15}-[0-9]{1,9}$`)
)

type chatStory struct {
	Time       int64
	Title, URL string
}

type chatLine struct {
	ID, Name      string
	Text          string        `json:",omitempty"`
	HTML          template.HTML `json:",omitempty"`
	Change        bool          `json:",omitempty"`
	Width, Height int           `json:",omitempty"`
	Sensitive     bool          `json:",omitempty"`
	Counts        [6]int
	Mine          string `json:",omitempty"`
	Refs          string `json:",omitempty"`
	// Older tabs need an empty Name to discard the original message.
	Removed bool `json:",omitempty"`
}

type chatBallot struct {
	ID, Target          string
	Source              string `json:",omitempty"`
	Ends                int64
	Yes, Need           int
	Passed, Voted, Late bool
	start               int64
}

type chatUpdate struct {
	Ballot                  *chatBallot `json:",omitempty"`
	Balance                 *int64      `json:",omitempty"`
	Now, PassUntil          int64
	Active                  int
	Cursor, First, Revision string
	Oldest                  string
	More, Reset             bool
	Lines                   []chatLine
	Avatars                 map[string]template.HTML
	News                    *[]chatStory `json:",omitempty"`
	Muted                   *[]string    `json:",omitempty"`
}

// Don't add a Redis query to ordinary page views. The existing header poll
// can use the same activity bit across requests, even after an app restart.
func (a *app) maintainChat(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		c := a.room.pool.Get()
		active, err := redis.Bool(chatScript.Do(c, a.prefix+"chat:", "trim"))
		c.Close()
		a.room.active.Store(active)
		if err != nil {
			log.Printf("Home chat unavailable (%T)", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Resolve the current title and visibility, including edits and moderation.
// Pass the revision back so quiet polls don't fetch story bodies.
func (q *request) chatAccess(rev, op, target string) (*chatUpdate, error) {
	if q.User == nil {
		return nil, &problem{http.StatusUnauthorized, "Sign in to join Home chat."}
	}
	c := q.primary.Get()
	result, err := redis.Values(chatAccessScript.Do(c, q.prefix, q.User.Name, rev, op, target))
	c.Close()
	if err != nil {
		return nil, err
	}
	if len(result) == 0 {
		return nil, &problem{http.StatusForbidden, "Chat is unavailable. See your moderation notices."}
	}
	page := new(chatUpdate)
	rest, err := redis.Scan(result, &page.Revision)
	if err != nil {
		return nil, err
	}
	switch page.Revision {
	case "limit":
		return nil, bad("You can mute up to 256 people. Unmute someone to add another.")
	case "unavailable":
		return nil, bad("You can only mute another chat member.")
	case "banned":
		end, err := redis.Int64(rest[0], nil)
		if err != nil {
			return nil, err
		}
		q.w.Header().Set("Retry-After", num(max(1, (end-time.Now().UnixMilli()+999)/1000)))
		return nil, &problem{http.StatusForbidden, q.lang.text("chat.suspension", time.UnixMilli(end).UTC().Format("15:04:05 UTC"))}
	}
	var fields []any
	rest, err = redis.Scan(rest, &page.PassUntil, &fields)
	if err != nil {
		return nil, err
	}
	if len(fields) > 0 {
		v := new(chatBallot)
		if _, err = redis.Scan(fields, &v.ID, &v.Target, &v.Source, &v.start, &v.Ends, &v.Yes, &v.Need, &v.Passed, &v.Voted); err != nil {
			return nil, err
		}
		page.Ballot = v
	}
	if len(rest) == 0 {
		return page, nil
	}
	muted, err := redis.Strings(rest[1], nil)
	if err != nil {
		return nil, err
	}
	page.Muted = &muted
	news := []chatStory{}
	page.News = &news
	entries, err := redis.Int64s(rest[0], nil)
	if err != nil {
		return nil, err
	}
	for len(entries) >= 2 {
		n := min(len(entries)/2, 32)
		ids := make([]int64, n)
		for i := range ids {
			ids[i] = entries[i*2]
		}
		stories, err := q.items(ids, "")
		if err != nil {
			return nil, err
		}
		for i, it := range stories {
			if it.Status == "live" && it.Sub == "" && it.Story() && !it.OffTop {
				news = append(news, chatStory{entries[2*i+1] * 1000, it.Title, it.Permalink()})
			}
		}
		entries = entries[n*2:]
	}
	return page, nil
}

// Validate the selected line and presence against the live chat database.
// Never use a target, activity count or admission time supplied by the browser.
func (q *request) chatVote(op, id string) (int64, error) {
	if q.User == nil {
		return 0, &problem{http.StatusUnauthorized, "Sign in to join Home chat."}
	}
	if op == "request-ban" && !chatID.MatchString(id) || op == "support-ban" && len(id) != 43 {
		return 0, bad("Invalid chat vote.")
	}
	c := q.room.pool.Get()
	proof, err := redis.Strings(chatScript.Do(c, q.prefix+"chat:", op, q.User.Name, "", id))
	c.Close()
	if err != nil {
		return 0, err
	}
	if len(proof) == 0 {
		return 0, errors.New("empty chat vote response")
	}
	switch proof[0] {
	case "inactive":
		return 0, bad("Join Home chat before voting. If you don’t see Join, open /chat in a new tab.")
	case "gone":
		return 0, bad("That message is no longer available.")
	case "small":
		return 0, bad("A chat ban needs at least two active voters besides the person named.")
	}
	if proof[0] != "ok" || len(proof) < 2 || op == "request-ban" && len(proof) != 4 {
		return 0, errors.New("invalid chat vote response")
	}
	var target, source, active string
	if op == "request-ban" {
		source, target, active, id = id, proof[2], proof[3], token()
	}
	balance, err := q.run(chatVoteScript, q.User.Name, op, id, target, source, active, proof[1])
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(balance, 10, 64)
}

// Compute the price on visible paragraphs, independently of screen width.
// Keep the original text for code formatting and transcript downloads.
func compactChatText(text string) string {
	text = chatNewlines(strings.TrimSpace(text))
	lines := strings.Split(text, "\n")
	out := lines[:0]
	blank := false
	for _, line := range lines {
		if blankChatLine(line) {
			blank = len(out) > 0
			continue
		}
		if blank {
			out = append(out, "")
			blank = false
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// Price the normalized source, independently of screen width and Markdown.
func longChatText(text string) bool {
	if utf8.RuneCountInString(text) > chatIncludedChars {
		return true
	}
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if line != "" {
			n++
		}
	}
	return n > 3
}

// The room and the ledger live on different Redis servers. Reserve a
// rate-limited send first. Retry the same draft with the same nonce so
// both the charge and the append are individually idempotent.
func (q *request) payForChat(nonce string) (*int64, error) {
	c := q.room.pool.Get()
	status, err := redis.String(chatScript.Do(c, q.prefix+"chat:", "prepare", q.User.Name, "", nonce))
	c.Close()
	if err != nil {
		return nil, err
	}
	switch status {
	case "slow":
		return nil, slowChat()
	case "sent":
		return nil, nil
	case "ready":
	default:
		return nil, errors.New("invalid chat payment response")
	}
	ticket := q.sign("chat-long", q.User.Name, nonce)
	amount, err := q.run(chatChargeScript, q.User.Name, "long", ticket)
	if err != nil {
		return nil, err
	}
	balance, err := strconv.ParseInt(amount, 10, 64)
	return &balance, err
}

func slowChat() error {
	return &problem{http.StatusTooManyRequests, "Please wait a few seconds and try again."}
}

func (q *request) chatPassRequired() error {
	// Older open tabs can show this plain-text error and retain the draft,
	// but have no purchase button or automatic version check.
	return &problem{http.StatusPaymentRequired, q.lang.text("chat.rejoin", chatPassCost)}
}

// Load the public summary only when a reader opens an avatar.
func (q *request) chatProfile(name string) error {
	if _, err := q.chatAccess("-", "profile", ""); err != nil {
		return err
	}
	user, err := q.lookup(name)
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "application/json")
	q.w.Header().Set("Cache-Control", "no-store")
	return json.NewEncoder(q.w).Encode(struct{ Joined, Bio string }{
		Joined: q.lang.day(user.Created),
		Bio:    user.Bio,
	})
}

func (q *request) chatSync(f url.Values) error {
	op, cursor, id, value := f.Get("op"), f.Get("cursor"), f.Get("id"), ""
	var file *multipart.FileHeader
	if q.r != nil && q.r.MultipartForm != nil {
		files := q.r.MultipartForm.File
		if op != "send" || len(files) != 1 || len(files["image"]) != 1 || !chatNonce.MatchString(f.Get("nonce")) {
			return invalidChatImage()
		}
		file = files["image"][0]
		id = f.Get("nonce")
	}
	var refs string
	var paid bool
	var balance *int64
	if cursor != "" && !chatID.MatchString(cursor) {
		return bad("Invalid chat cursor.")
	}
	var target string
	switch op {
	case "read":
	case "profile":
		return q.chatProfile(f.Get("target"))
	case "mute", "unmute":
		target = f.Get("target")
		if !username.MatchString(target) || q.User == nil || target == q.User.Name {
			return bad("Choose another chat member.")
		}
	case "join":
		if q.User == nil {
			return &problem{http.StatusUnauthorized, "Sign in to join Home chat."}
		}
		if f.Get("cost") != num(chatPassCost) {
			return bad(q.lang.text("chat.confirm_price", chatPassCost))
		}
		// Avoid taking payment when the separate chat server is offline.
		c := q.room.pool.Get()
		_, err := c.Do("PING")
		c.Close()
		if err != nil {
			return err
		}
		amount, err := q.run(chatChargeScript, q.User.Name, "join")
		if err != nil {
			return err
		}
		n, err := strconv.ParseInt(amount, 10, 64)
		if err != nil {
			return err
		}
		balance = &n
		op = "read"
	case "request-ban", "support-ban":
		amount, err := q.chatVote(op, id)
		if err != nil {
			return err
		}
		balance = &amount
		op = "read"
	case "older":
		if cursor == "" {
			return bad("Missing history cursor.")
		}
	case "send":
		value = strings.Trim(strings.ReplaceAll(f.Get("text"), "\r\n", "\n"), "\n")
		if value == "" && file == nil || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 1600 || strings.IndexFunc(value, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) >= 0 {
			return bad("Write a message of up to 1,600 characters.")
		}
		compact := compactChatText(value)
		if compact == "" {
			if file == nil {
				return bad("Write a visible chat message.")
			}
			value = ""
		}
		paid = longChatText(compact)
		if paid {
			id = f.Get("nonce")
			if f.Get("cost") != "3" || !chatNonce.MatchString(id) {
				return bad("Long messages cost 3 streetcred. Confirm the price before sending.")
			}
		}
		// A selected occurrence is addressed by nick and ordinal. Never accept
		// copied quotes, or let a client request arbitrary keys from Lua.
		refs = f.Get("refs")
		if refs != "" {
			parts := strings.Split(refs, ",")
			if len(parts) > 8 {
				return bad("Link up to eight messages at a time.")
			}
			for _, ref := range parts {
				key, target, _ := strings.Cut(ref, "=")
				name, index, _ := strings.Cut(key, ".")
				n, err := strconv.Atoi(index)
				if !username.MatchString(name) || !chatID.MatchString(target) || err != nil || n < 0 || n >= 400 || strconv.Itoa(n) != index || !strings.Contains(value, "@"+name) {
					return bad("Invalid message reference.")
				}
			}
		}
	case "react", "remove":
		if !chatID.MatchString(id) {
			return bad("Invalid message.")
		}
		if op == "remove" && !q.User.HomeModerator() {
			return &problem{http.StatusForbidden, "Only Home moderators can remove a message."}
		}
		value = f.Get("kind")
		switch value {
		case "", "love", "fun", "insightful", "thanks", "wtf", "sad":
		default:
			return bad("Unknown reaction.")
		}
	default:
		return bad("Unknown chat action.")
	}
	page, err := q.chatAccess(f.Get("revision"), op, target)
	if err != nil {
		return err
	}
	if op == "mute" || op == "unmute" {
		op = "read"
	}
	if page.PassUntil == 0 && (op == "send" || op == "react") {
		return q.chatPassRequired()
	}
	var pic chatPicture
	if file != nil {
		pic, err = readChatImage(file, q.room.filter)
		if err != nil {
			return err
		}
	}
	var banned string
	var start any
	if paid {
		balance, err = q.payForChat(id)
		if err != nil {
			return err
		}
		if balance == nil {
			op = "read"
		} else {
			op = "paid"
		}
	}
	// A paid action can race a vote or mining in another tab. Pair the
	// current amount with its transaction number, never the pre-charge one.
	if balance != nil {
		var snapshot account
		values, err := redis.Values(q.do("HMGET", q.prefix+"u:"+q.User.Name, "balance", "tx", "held"))
		if err != nil {
			return err
		}
		if _, err := redis.Scan(values, &snapshot.Balance, &snapshot.BalanceSeq, &snapshot.Held); err != nil {
			return err
		}
		page.Balance = &snapshot.Balance
		q.balanceHeader(&snapshot)
	} else if op == "read" {
		page.Balance = &q.User.Balance
		q.balanceHeader(q.User)
	}
	if v := page.Ballot; v != nil {
		start = v.start
		if v.Passed && (f.Get("op") == "request-ban" || f.Get("op") == "support-ban") {
			banned = v.Target
		}
	}
	c := q.room.pool.Get()
	args := []any{q.prefix + "chat:", op, q.User.Name, cursor, id, value, refs, start, banned, page.PassUntil}
	if file != nil && op != "read" {
		args = append(args, pic.width, pic.height, pic.full, pic.thumb, pic.sensitive)
	}
	result, err := redis.Values(chatScript.Do(c, args...))
	c.Close()
	if err != nil {
		return err
	}
	var status string
	result, err = redis.Scan(result, &status)
	if err != nil {
		return err
	}
	switch status {
	case "expired":
		return q.chatPassRequired()
	case "gone":
		return &problem{http.StatusGone, "This message has expired or been removed."}
	case "slow":
		return slowChat()
	}
	if op == "send" || op == "paid" {
		q.room.active.Store(true)
	}
	var rows []any
	var since int64
	if _, err = redis.Scan(result, &page.Now, &page.Active, &page.Cursor, &page.First, &page.More, &rows, &since, &page.Oldest, &page.Reset); err != nil {
		return err
	}
	if v := page.Ballot; v != nil {
		v.Late = since == 0 || since > v.start
	}
	page.Avatars = make(map[string]template.HTML)
	// Silenced users can outlast their messages in the room history.
	if page.Muted != nil {
		for _, name := range *page.Muted {
			page.Avatars[name] = ""
		}
	}
	for _, raw := range rows {
		row, err := redis.Values(raw, nil)
		if err != nil {
			return err
		}
		var line chatLine
		v := &line.Counts
		if _, err = redis.Scan(row, &line.ID, &line.Change, &line.Name, &line.Text, &line.Mine, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &line.Refs, &line.Removed, &line.Width, &line.Height, &line.Sensitive); err != nil {
			return err
		}
		if line.Name != "" {
			if line.Change {
				line.Text = ""
			} else {
				line.HTML = chatBody(line.Text)
				page.Avatars[line.Name] = ""
			}
		}
		page.Lines = append(page.Lines, line)
	}
	if len(page.Avatars) > 0 {
		c := q.primary.Get()
		defer c.Close()
		names := make([]string, 0, len(page.Avatars))
		for name := range page.Avatars {
			if err := c.Send("HGET", q.prefix+"u:"+name, "avatar"); err != nil {
				return err
			}
			names = append(names, name)
		}
		if err := c.Flush(); err != nil {
			return err
		}
		for _, name := range names {
			pixels, err := redis.String(c.Receive())
			if err != nil && err != redis.ErrNil {
				return err
			}
			page.Avatars[name] = avatar(name, pixels)
		}
	}
	q.w.Header().Set("Content-Type", "application/json")
	q.w.Header().Set("Cache-Control", "no-store")
	return json.NewEncoder(q.w).Encode(page)
}
