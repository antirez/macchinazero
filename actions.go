package main

import (
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

var (
	communities   = calendarScript("community", 1, "ledger", "founding_team", "holds")
	accounts      = calendarScript("account", 1, "ledger", "earnings", "revoke")
	sessions      = script("session", "revoke")
	publish       = calendarScript("publish", 1, "front", "ledger", "inbox", "community_links", "visible")
	moderate      = calendarScript("moderate", 1, "front", "ledger", "inbox", "community_links", "authority", "modlog", "detach", "preview_refs")
	mergeBatch    = script("merge", "front", "inbox")
	votes         = calendarScript("vote", 1, "front", "ledger", "earnings", "visible", "cast_vote")
	username      = regexp.MustCompile("^[a-z0-9][a-z0-9_]{2,15}$")
	communityName = regexp.MustCompile("^[a-z0-9]{2,20}$")
)

type account struct {
	CommentChoice                    string
	CardNotice                       string
	earnedDay, earned                int64
	Serial                           int64
	Bio, Website                     string
	ProfileLocked                    bool
	ProfileVersion                   int64
	Avatar                           string
	AvatarLocked                     bool
	keyHash                          string
	passkeyVersion                   string
	HasPasskeys, offerPasskey        bool
	Name                             string
	Balance, Held, Created, Accepted int64
	BalanceSeq                       int64
	Stories                          int64
	Spent                            int64
	SpentPartial                     bool
	Founder, Mod, Linked             bool
	Moderates, Founds, Creates       []string
	Headline                         string
	NewTab                           bool
	Welcome, WelcomePending          bool
}

func (u *account) needsCommentRules() bool {
	return u != nil && u.CommentChoice != "accepted-v2"
}

// Existing v1 extensions still govern a closure before the member returns.
func (u *account) CoversEarlier() bool {
	return u.CommentChoice == "accepted-v2" || u.CommentChoice == "extend"
}

func (s *store) lookup(name string) (*account, error) {
	if !username.MatchString(name) {
		return nil, missing()
	}
	m, err := redis.StringMap(s.do("HGETALL", s.prefix+"u:"+name))
	if err != nil {
		return nil, err
	}
	if m["created"] == "" {
		return nil, missing()
	}
	moderates, founds, creates := communityRoles(m)
	return &account{Name: name, Serial: number(m["serial"]), Bio: m["bio"], Website: m["website"], ProfileLocked: m["profile_locked"] == "1", ProfileVersion: number(m["profile_version"]),
		CommentChoice: m["comment_choice_v1"], CardNotice: m["card_notice"],
		passkeyVersion: m["passkey_version"], HasPasskeys: number(m["passkeys"]) > 0, offerPasskey: m["passkey_offer"] == "1",
		Avatar: m["avatar"], AvatarLocked: m["avatar_locked"] == "1", keyHash: m["key"], Created: number(m["created"]),
		Balance: number(m["balance"]), Held: number(m["held"]), BalanceSeq: number(m["tx"]), Accepted: number(m["accepted"]),
		Stories:   number(m["stories"]),
		earnedDay: number(m["earned_day"]), earned: number(m["earned"]),
		Spent: number(m["spent"]), SpentPartial: m["spent_partial"] == "1",
		Welcome: m["welcome"] == "42", WelcomePending: m["welcome_pending"] == "1",
		Headline: m["headline"], NewTab: m["tab"] == "new",
		Mod: m["founder"] == "1" && m["mod"] == "1", Moderates: moderates, Founds: founds, Creates: creates,
		Founder: m["founder"] == "1", Linked: m["telegram"] != ""}, nil
}

// The ledger sequence orders snapshots even when concurrent replies arrive
// in reverse order. Include holds because they count towards the mining cap.
func (q *request) balanceHeader() {
	u := q.User
	q.w.Header().Set("X-Streetcred", num(u.Balance)+":"+num(u.BalanceSeq)+":"+num(u.Held))
}

// Mining and transfers return the account snapshot from the same atomic
// operation as the charge. The amount is the award or the recipient's net.
func (u *account) applyReceipt(receipt string) string {
	balance, rest, _ := strings.Cut(receipt, ":")
	amount, rest, _ := strings.Cut(rest, ":")
	seq, held, _ := strings.Cut(rest, ":")
	u.Balance, u.BalanceSeq, u.Held = number(balance), number(seq), number(held)
	return amount
}

// A short fingerprint binds sessions to the key that authorized them. A
// rotation invalidates every existing session without scanning session keys.
func (u *account) generation() string { return digest(u.keyHash)[:24] }

func (u *account) accepts(key string) bool {
	return hmac.Equal([]byte(u.keyHash), []byte(digest(key)))
}

func (q *request) login(name, key string) error {
	user, err := q.lookup(name)
	if err != nil {
		if _, ok := err.(*problem); ok {
			return bad("Incorrect username or access key.")
		}
		return err
	}
	if !user.accepts(key) {
		return bad("Incorrect username or access key.")
	}
	return q.startSession(user)
}

func (s *store) createFounder(name string) (string, error) {
	if !username.MatchString(name) {
		return "", bad("Use 3–16 lowercase letters, digits or underscores. Start with a letter or digit.")
	}
	key := "mz_" + token()
	now, err := redis.Strings(s.do("TIME"))
	if err != nil {
		return "", err
	}
	_, err = s.run(accounts, "founder", number(now[0]), name, digest(key), s.retiredID(name))
	return key, err
}

// Normalize separators as well as case so "site_admin" and "SiteAdmin"
// cannot claim an official role. Existing logins are unaffected.
func reservedUsername(name string) bool {
	switch strings.ReplaceAll(strings.ToLower(name), "_", "") {
	case "admin", "admins", "administrator", "mod", "mods", "moderator", "moderators",
		"staff", "support", "macchinazero", "macchinazeroapp", "macchinazerobot", "macchinazerohelp",
		"siteadmin", "sitemoderator", "root", "system", "official", "team", "webmaster", "helpdesk", "security":
		return true
	}
	return false
}

// Until the reader saves the key, don't claim the username, create a
// session or spend a welcome gift. Only the key's digest comes back.
func (q *request) prepareSignup(f url.Values) error {
	name := strings.ToLower(strings.TrimSpace(f.Get("name")))
	if !username.MatchString(name) {
		return bad("Use 3–16 letters, digits or underscores. Start with a letter or digit.")
	}
	if reservedUsername(name) {
		return bad("That username is reserved.")
	}
	ticket := f.Get("ticket")
	if _, err := q.verify(ticket, f.Get("proof"), "join", q.CSRF, q.Now); err != nil {
		return err
	}
	taken, err := redis.Bool(q.do("EXISTS", q.prefix+"u:"+name))
	if err != nil {
		return err
	}
	if !taken {
		_, err = redis.String(q.do("ZSCORE", q.prefix+"retired", q.retiredID(name)))
		if err != nil && err != redis.ErrNil {
			return err
		}
		taken = err == nil
	}
	if taken {
		return bad("That username is taken.")
	}
	// A browser may resubmit the same POST on reload. Derive a stable
	// key for this guest and random ticket so the saved copy still works.
	key := "mz_" + q.sign("signup-key", q.CSRF, name+"."+ticket)
	level, _, _ := strings.Cut(ticket, ".")
	return q.offerKey("join", name, key, digest(ticket)+":"+level)
}

func (q *request) post(path string, f url.Values) error {
	name := q.viewer()
	if path == "/passkeys/options" {
		return q.passkeyOptions(f)
	}
	if path == "/recover" || strings.HasPrefix(path, "/telegram/") {
		return q.telegramAction(path, f)
	}
	if path == "/privacy/contact" || path == "/privacy/requests" {
		return q.privacyAction(path, f)
	}
	if path == "/anonymous" {
		return q.submit(f, true)
	}
	if path == "/anonymous/comment" {
		err := q.comment(f, true)
		// A mistyped or spent pass shouldn't cost the writer their draft.
		// Redisplay only for the same, still-open discussion. Never echo the pass.
		if refusal, ok := err.(*problem); ok && refusal.code == 400 && !q.publicationRequest() {
			p := &page{request: q, Path: path, Message: q.lang.problem(refusal.message), Draft: f.Get("text")}
			if p.anonymousComment(f.Get("parent")) == nil && num(p.Story.ID) == f.Get("root") {
				return q.render(refusal.code, p)
			}
		}
		return err
	}
	if name == "" {
		switch path {
		case "/join":
			return q.prepareSignup(f)
		case "/join/confirm":
			return q.confirmKey("join", f)
		case "/recover/confirm":
			return q.confirmKey("recover", f)
		case "/login":
			if f.Has("passkey") {
				if err := q.passkeyLogin(f); err != nil {
					return err
				}
				return q.redirect(localPath(f.Get("next")))
			}
			user := strings.ToLower(strings.TrimSpace(f.Get("name")))
			if err := q.login(user, strings.TrimSpace(f.Get("key"))); err != nil {
				return err
			}
			return q.redirect(localPath(f.Get("next")))
		}
		return &problem{401, "Sign in to continue."}
	}
	switch path {
	case "/passkeys/add":
		return q.beginPasskey(f)
	case "/passkeys/register":
		return q.registerPasskey(f)
	case "/passkeys/manage":
		return q.managePasskey(f)
	case "/account/delete":
		return q.deleteAccount(f)
	case "/account/export":
		return q.exportAccount(f)
	case "/account/profile":
		return q.changeProfile(f)
	case "/account/timezone":
		return q.setTimeZone(f.Get("timezone"))
	case "/account/language":
		return q.setLanguage(locale(f.Get("language")))
	case "/account/comments":
		if len(f["accept"]) != 1 || f.Get("accept") != "v2" || f.Has("choice") || f.Has("previous") {
			return bad("Reload the page to review the posting rules.")
		}
		if _, err := q.run(accounts, "accept-comments", q.Now, name, q.User.keyHash); err != nil {
			return err
		}
		return q.redirect(localPath(f.Get("next")))
	case "/account/links":
		headline, tab := f.Get("headline"), f.Get("tab")
		if (headline != "external" && headline != "comments") || (tab != "same" && tab != "new") {
			return bad("Choose how to open story links.")
		}
		if _, err := q.run(accounts, "links", q.Now, name, headline, tab); err != nil {
			return err
		}
		return q.redirect("/account?saved=links#story-links")
	case "/account/avatar":
		return q.changeAvatar(f)
	case "/rotate":
		if err := q.requireCredential(path, f); err != nil {
			return err
		}
		proof := q.User.generation()
		if f.Has("passkey") {
			// Revocation must also invalidate a key already shown for confirmation.
			proof += ":" + q.User.passkeyVersion
		}
		key := "mz_" + q.sign("rotate-key", q.CSRF, q.User.keyHash+"."+proof)
		return q.offerKey("rotate", name, key, proof)
	case "/rotate/confirm":
		return q.confirmKey("rotate", f)
	case "/logout":
		op := "logout"
		if f.Get("scope") == "all" {
			if err := q.requireCredential(path, f); err != nil {
				return err
			}
			op = "logout-all"
		}
		if _, err := q.run(sessions, op, name, digest(q.cookie("session")), q.User.keyHash); err != nil {
			return err
		}
		q.setCookie("session", "", -1)
		return q.redirect("/")
	case "/reading":
		state, err := q.run(accounts, "reading", q.Now, name)
		if err != nil {
			return err
		}
		q.balanceHeader()
		if state != "ready" {
			q.w.WriteHeader(http.StatusNoContent)
			return nil
		}
		q.w.Header().Set("Content-Type", "application/json")
		return json.NewEncoder(q.w).Encode(q.challenge("visit", name, q.Now))
	case "/visit":
		stamp, err := q.verify(f.Get("ticket"), f.Get("proof"), "visit", name, q.Now)
		if err != nil {
			return err
		}
		result, err := q.run(accounts, "visit", q.Now, name, stamp)
		if err != nil {
			return err
		}
		earned := q.User.applyReceipt(result)
		q.balanceHeader()
		q.w.Header().Set("X-Streetcred-Earned", earned)
		q.w.Header().Set("Content-Type", "text/plain")
		// Already open tabs expect just the new balance in the response body.
		fmt.Fprint(q.w, q.User.Balance)
		return nil
	case "/submit":
		return q.submit(f, false)
	case "/comment":
		return q.comment(f, false)
	case "/edit", "/delete", "/anonymize", "/edit/preview":
		return q.changeItem(path, f)
	case "/replies/read":
		return q.readReplies(f)
	case "/vote":
		return q.vote(f)
	case "/send":
		return q.transfer(f)
	case "/community/description":
		return q.changeDescription(f)
	case "/story/subscribe":
		id, err := parseID(f.Get("id"))
		if err != nil {
			return err
		}
		if _, err := q.run(storySubscription, f.Get("action"), q.Now, name, id); err != nil {
			return err
		}
		next := localPath(f.Get("next"))
		if strings.HasPrefix(next, "/item/") {
			path, _, _ := strings.Cut(next, "#")
			next = path + "#comments"
		}
		return q.redirect(next)
	case "/subscribe":
		sub, op := f.Get("sub"), f.Get("action")
		if !communityName.MatchString(sub) || (op != "subscribe" && op != "unsubscribe") {
			return bad("Invalid subscription.")
		}
		if _, err := q.run(communities, op, q.Now, name, sub); err != nil {
			return err
		}
		return q.redirect(communityReturn(f))
	case "/propose", "/back", "/withdraw":
		return q.founding(path, f)
	case "/cards", "/account/cards":
		return q.cardAction(path, f)
	case "/review":
		return q.decide(f)
	case "/admins", "/moderators": // Also accept forms opened before the rename.
		return q.changeModerator(f)
	case "/founders":
		return q.founderAction(f)
	}
	return missing()
}

func validText(text string, max int) bool {
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > max {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}

// Keep the original URL for display. Preview lookups have stricter rules.
func linkKey(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || !validText(raw, 2048) || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.Hostname() == "" || strings.ContainsAny(raw, "\\ \t\r\n") || strings.Contains(u.Host, "%") {
		return "", bad("Enter a full HTTP or HTTPS URL without credentials.")
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/"
	}
	// Ignore simple section anchors, but keep hash routes such as #/news/1
	// and #!article. A false match would spend the reader's streetcred.
	if sectionAnchor.MatchString(u.Fragment) {
		u.Fragment = ""
	}
	// Query() silently drops fields it cannot parse (including semicolons).
	// Strip only known trackers, retaining order and the exact remaining bytes.
	fields := strings.Split(u.RawQuery, "&")
	keep := fields[:0]
	for _, field := range fields {
		key, _, _ := strings.Cut(field, "=")
		name, err := url.QueryUnescape(key)
		if err != nil || !trackingParameter(name) {
			keep = append(keep, field)
		}
	}
	u.RawQuery = strings.Join(keep, "&")
	u.ForceQuery = false
	return digest(u.String()), nil
}

var sectionAnchor = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func trackingParameter(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "utm_") || name == "fbclid" || name == "gclid"
}

// Before community-specific reservations the index discarded all fragments
// and re-encoded the query. Use it only to locate a candidate for comparison.
func legacyLinkKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/"
	}
	u.Fragment, u.ForceQuery = "", false
	query := u.Query()
	for k := range query {
		if trackingParameter(k) {
			query.Del(k)
		}
	}
	u.RawQuery = query.Encode()
	return digest(u.String())
}

func storyTitle(f url.Values) (string, error) {
	title := strings.TrimSpace(f.Get("title"))
	if !validText(title, 140) || strings.ContainsAny(title, "\n\r\t") {
		return "", bad("Use a single-line title up to 140 characters.")
	}
	return title, nil
}

func (q *request) submit(f url.Values, prepaid bool) error {
	sub, err := q.postingCommunity(f)
	if err != nil {
		return err
	}
	err = q.submitStory(sub, f, prepaid)
	// Writing mode keeps its own draft and displays errors inline. Give
	// ordinary forms the same chance to correct a link without losing text.
	if prepaid || q.publicationRequest() || (!f.Has("lookup") && f.Get("url") == "") {
		return err
	}
	if refusal, ok := err.(*problem); ok && refusal.code == 400 {
		return q.returnDraft(sub, f, refusal.code, refusal.message)
	}
	return err
}

func (q *request) returnDraft(sub string, f url.Values, code int, message string) error {
	return q.render(code, &page{request: q, View: "submit", Path: "/submit", Sub: sub,
		Title: q.lang.text("title.submit_to", communityLabel(sub)), Message: q.lang.problem(message),
		Submission: &content{Title: f.Get("title"), URL: f.Get("url"), Text: f.Get("text")}})
}

func (q *request) submitStory(sub string, f url.Values, prepaid bool) error {
	if f.Has("lookup") {
		mode := f.Get("lookup")
		if prepaid || f.Has("pass") || f.Has("byline") || f.Has("separate") || len(f["lookup"]) != 1 || (mode != "find" && mode != "upvote") {
			return bad("Invalid link lookup.")
		}
		// Older open forms may still send "upvote". Lookups are always free.
		return q.findDiscussion(sub, f)
	}
	title, err := storyTitle(f)
	if err != nil {
		return err
	}
	it := &item{Sub: sub, content: content{
		Title: title, URL: strings.TrimSpace(f.Get("url"))}}
	it.Text, err = storyText(f.Get("text"), it.URL)
	if err != nil {
		return err
	}
	var duplicate string
	if it.URL != "" {
		duplicate, err = linkKey(it.URL)
		if err != nil {
			return err
		}
	}
	if f.Has("separate") {
		if prepaid || duplicate == "" || !q.reviewedLink(f, sub, duplicate) {
			return bad("This confirmation is no longer valid. Review your story before submitting again.")
		}
		it.reviewed = f.Get("reviewed")
	}
	return q.publishItem(it, duplicate, f, prepaid)
}

// A reader who cannot afford a story can still open an existing link.
func (q *request) findDiscussion(sub string, f url.Values) error {
	link := strings.TrimSpace(f.Get("url"))
	hash, err := linkKey(link)
	if err != nil {
		return err
	}
	text, err := storyText(f.Get("text"), link)
	if err != nil {
		return err
	}
	result, err := q.runPublish(link, hash, "lookup", q.Now, q.viewer(), sub, hash)
	if err != nil {
		return err
	}
	if result != "absent" {
		title, _ := storyTitle(f) // A free lookup does not require a title.
		return q.existingStory(result, content{Title: title, URL: link, Text: text}, false)
	}
	const message = "No one posted this link here in the last 24 hours. A new story costs 4 streetcred."
	if q.publicationRequest() {
		return bad(message)
	}
	return q.returnDraft(sub, f, http.StatusOK, message)
}

func commentText(f url.Values) (string, error) {
	text := strings.Trim(f.Get("text"), "\r\n")
	if strings.TrimSpace(text) == "" || !validText(text, 4000) {
		return "", bad("Use 1–4,000 characters for your comment.")
	}
	return text, nil
}

func (q *request) comment(f url.Values, prepaid bool) error {
	root, err := parseID(f.Get("root"))
	if err != nil {
		return err
	}
	parent, err := parseID(f.Get("parent"))
	if err != nil {
		return err
	}
	text, err := commentText(f)
	if err != nil {
		return err
	}
	it := &item{Root: root, Parent: parent, content: content{Text: text}}
	return q.publishItem(it, "", f, prepaid)
}

// A cooldown is a definitive refusal, so insert can discard the provisional
// body. Carry the remaining Redis lifetime through to the HTTP response.
type postCooldown int64

func (wait postCooldown) message(lang locale) string {
	if wait == 1 {
		return lang.text("retry.one_second")
	}
	return lang.text("retry.seconds", wait)
}

func (wait postCooldown) Error() string { return wait.message(english) }

func (wait postCooldown) Unwrap() error {
	return &problem{http.StatusTooManyRequests, wait.Error()}
}

type postRetry struct {
	After              int64
	Price              int
	Reviewed, Separate string
}

// An invalid anonymous request must never fall back to publishing by name.
// Only the legacy redemption routes accept an already paid, unexpired pass.
func (q *request) publishItem(it *item, duplicate string, f url.Values, prepaid bool) error {
	byline := f.Get("byline")
	var pass string
	if prepaid {
		raw := strings.TrimSpace(f.Get("pass"))
		_, valid := q.check(raw, "pass", "", q.Now, 30*86400)
		if !valid || q.User != nil || len(f["pass"]) != 1 || f.Has("byline") {
			return bad("Invalid or expired pass.")
		}
		pass = digest(raw)
	} else if f.Has("pass") || len(f["byline"]) != 1 || (byline != "named" && byline != "anonymous") {
		return bad("Missing or invalid byline. Copy your draft and reload the form before posting.")
	}
	if !prepaid && byline == "named" && it.Story() {
		if handled, err := q.confirmStoryPrice(f, it, it.content); handled {
			return err
		}
	}
	if prepaid || byline == "anonymous" {
		it.Author = anonymousAuthor()
	} else if !it.Story() && f.Get("comment_policy") != "1" {
		return bad("The comment rules have changed. Copy your draft and reload to review them before posting.")
	}
	// Match only an identical retry from this form and session. The short-
	// lived Redis key contains no text, username, pass or client identifier.
	var receipt string
	if q.r != nil {
		if key := q.r.Header.Get("X-Publication-Key"); key != "" && len(key) <= 64 && q.publicationRequest() {
			receipt = q.sign("publication", q.CSRF, key+"\x00"+q.r.URL.RequestURI()+"\x00"+digest(f.Encode()))
		}
	}
	result, err := q.insertOnce(it, q.viewer(), duplicate, pass, q.Now, receipt)
	if wait, ok := err.(postCooldown); ok {
		q.w.Header().Set("Retry-After", num(int64(wait)))
		if !q.publicationRequest() {
			// Native submissions (including tabs opened before the JS update)
			// must retain the exact draft, destination and chosen byline.
			retry := &postRetry{After: int64(wait), Price: 1}
			if it.Story() {
				retry.Price = storyPrice(it.Text)
				retry.Reviewed, retry.Separate = it.reviewed, f.Get("separate")
			}
			if byline == "anonymous" {
				retry.Price = 12
			}
			return q.render(http.StatusTooManyRequests, &page{
				request: q, View: "post-retry", Path: q.r.URL.Path, Sub: it.Sub,
				Title: q.lang.text("retry.draft"), Message: wait.message(q.lang), Target: it, Mode: byline,
				Draft: f.Get("text"), Retry: retry,
			})
		}
	}
	if err != nil {
		return err
	}
	if strings.HasPrefix(result, "duplicate:") {
		return q.existingStory(result, it.content, prepaid || byline == "anonymous")
	}
	if saved, ok := strings.CutPrefix(result, "published:"); ok {
		if it.Story() {
			it.Root = number(saved)
		}
		it.ID = number(saved)
	} else if result == "live" {
		q.queueLinks(it, bareLinks(it.Text, it.Story()))
	}
	return q.publicationResult(it.Permalink(), http.StatusCreated)
}

func (q *request) unreadReplies() (int, error) {
	return redis.Int(q.do("ZCARD", q.prefix+"alerts:"+q.viewer()))
}

// Acknowledge only IDs seen by this reader. A reply arriving while a
// page is open must survive the acknowledgement, even in another tab.
func (q *request) readReplies(f url.Values) error {
	if len(f["id"]) > commentBatch {
		return bad("Too many replies.")
	}
	args := redis.Args{}.Add(q.prefix).Add(q.viewer())
	for _, raw := range f["id"] {
		id, err := parseID(raw)
		if err != nil {
			return err
		}
		args = args.Add(id)
	}
	if len(args) > 2 {
		c := q.primary.Get()
		_, err := acknowledge.Do(c, args...)
		c.Close()
		if err != nil {
			return err
		}
	}
	if next := f.Get("next"); next != "" {
		return q.redirect(localPath(next))
	}
	n, err := q.unreadReplies()
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "text/plain")
	fmt.Fprint(q.w, n)
	return nil
}

func (q *request) vote(f url.Values) error {
	name := q.viewer()
	id, err := parseID(f.Get("id"))
	if err != nil {
		return err
	}
	op := f.Get("action")
	var result string
	switch op {
	case "down":
		// With JavaScript off the first POST opens a confirmation page.
		// It also protects readers using a form from before the price change.
		if f.Get("cost") == "" {
			it, err := q.get(id, name)
			if err != nil {
				return err
			}
			if it.Status != "live" {
				return missing()
			}
			return q.render(200, &page{request: q, View: "downvote", Title: q.lang.text("title.are_you_sure"),
				Return: localPath(f.Get("next")), Target: it})
		}
		result, err = q.run(votes, op, q.Now, name, id, f.Get("cost"))
	case "up", "undo", "save", "love", "fun", "insightful", "thanks", "wtf", "sad":
		result, err = q.run(votes, op, q.Now, name, id)
	case "report":
		// Old forms and browsers without dialog support take a full-page
		// confirmation path. Opening it never records a report.
		if f.Get("confirm") != "report" || f.Get("cost") != "1" {
			it, err := q.get(id, name)
			if err != nil {
				return err
			}
			if it.Status != "live" || it.Author == name {
				return bad("You can only report another member’s story or comment.")
			}
			title := q.lang.text("title.report_comment")
			if it.Story() {
				title = q.lang.text("title.report_story")
			}
			return q.render(200, &page{request: q, View: "report", Title: title,
				Return: localPath(f.Get("next")), Target: it})
		}
		if !validReason(f.Get("reason")) {
			return bad("Choose a reason for your report.")
		}
		result, err = q.run(moderate, op, q.Now, name, id, q.Reports, q.model != nil, f.Get("reason"), f.Get("version"))
	default:
		return bad("Unknown action.")
	}
	if err != nil {
		return err
	}
	if cost, short := strings.CutPrefix(result, "insufficient:"); short {
		// Use the price Redis checked, even if this tab has an old balance.
		return q.render(http.StatusBadRequest, &page{request: q, View: "vote-credit",
			Title: q.lang.text("notice.vote_not_recorded"), Message: cost, Return: localPath(f.Get("next"))})
	}
	if result == "absent" {
		if q.r.Header.Get("X-Fragment") == "vote" {
			q.w.WriteHeader(http.StatusNoContent)
			return nil
		}
		return q.redirect("/")
	}
	if q.r.Header.Get("X-Fragment") == "vote" {
		it, err := q.get(id, name)
		if err != nil {
			return err
		}
		if it.Status != "live" {
			return missing()
		}
		q.User, err = q.lookup(name)
		if err != nil {
			return err
		}
		p := &page{request: q, Return: localPath(f.Get("next")), Message: result}
		q.balanceHeader()
		q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
		return q.templates().ExecuteTemplate(q.w, "vote-result", row{p, it})
	}
	return q.redirect(localPath(f.Get("next")))
}

func (q *request) transfer(f url.Values) error {
	name := q.viewer()
	if !q.User.Founder {
		return missing()
	}
	if err := q.requireCredential("/send", f); err != nil {
		return err
	}
	nonce := f.Get("nonce")
	if _, ok := q.check(nonce, "transfer", name, q.Now, 900); !ok {
		return bad("Transfer expired. Start again.")
	}
	to := strings.ToLower(strings.TrimSpace(f.Get("to")))
	amount := number(f.Get("amount"))
	if !username.MatchString(to) || amount < 2 || amount > 4096 {
		return bad("Check the username and amount.")
	}
	receipt, err := q.run(accounts, "send", q.Now, name, to, amount, digest(nonce))
	if err != nil {
		return err
	}
	net := q.User.applyReceipt(receipt)
	return q.render(200, &page{request: q, View: "message", Title: q.lang.text("title.transfer_sent"),
		Message: q.lang.text("notice.s_received_s_streetcred_the_fee_was", to, net, amount-number(net))})
}
