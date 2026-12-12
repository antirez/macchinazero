package main

import (
	"cmp"
	"math"
	"net/url"
	"slices"
	"strings"

	"github.com/gomodule/redigo/redis"
)

const (
	feedSize     = 25
	commentBatch = 100
)

type page struct {
	Board           *moderatorList
	Decisions       []moderationEntry
	NominationCount int
	ScopedReview    bool
	Notes           []privateNote
	RequestCount    int
	Counts          accountStats
	Founders        []string
	FounderAvatars  []string
	Opened          int64
	Followed        []string
	*request
	View, Title, Message     string
	Draft                    string
	Path, Next, Prev, Return string
	Secret, Sub, Mode, Query string
	Items                    []*item
	Transactions             []transaction
	Fresh                    []*item
	Story, Target            *item
	PinID                    int64
	Pin                      *pinSlot
	Profile                  *account
	Subs                     []string
	Proposals                []proposal
	Proposal                 *proposal
	Latest, Since            int64
	Closed                   bool
	UnreadReplies            int
	ShowWelcome              bool
	Offer                    *keyOffer
}

func (q *request) read(path string) error {
	args := q.r.URL.Query()
	p := &page{request: q, Path: path, Return: localPath(q.r.URL.RequestURI()), View: "feed"}
	pageNo := number(args.Get("page"))
	if pageNo < 1 {
		pageNo = 1
	}
	if pageNo > 10000 && !strings.HasPrefix(path, "/item/") {
		return missing()
	}
	if q.User != nil && (path == "/" || path == "/following" || path == "/communities" || strings.HasPrefix(path, "/s/")) {
		if err := p.subscriptions(); err != nil {
			return err
		}
	}
	key := ""
	switch path {
	case "/":
		p.Title, key = "Top", "top"
	case "/following":
		if q.User == nil {
			return q.loginRedirect()
		}
		p.Title = "Following"
		if err := p.following(); err != nil {
			return err
		}
	case "/new":
		p.Title, key = "New", "new"
	case "/comments":
		p.Title, key = "Comments", "comments"
	case "/modlog":
		if err := p.moderationLog(pageNo); err != nil {
			return err
		}
	case "/search":
		p.Title, p.Query = "Search recent titles", strings.TrimSpace(args.Get("q"))
		if p.Query != "" {
			words := terms(p.Query)
			if len(words) == 0 {
				return bad("Search for a word of at least two characters.")
			}
			key = "word:" + words[0]
		}
	case "/edit", "/delete":
		if q.User == nil {
			return q.loginRedirect()
		}
		if err := p.authorForm(path, args.Get("id")); err != nil {
			return err
		}
		if p.View == "edit-comment" && args.Get("saved") == num(p.Target.Version) {
			p.Message = "Saved"
		}
	case "/privacy", "/privacy/requests":
		if err := p.privacyPage(); err != nil {
			return err
		}
	case "/account/deleted":
		return q.deletionStatus()
	case "/account/delete":
		if q.User == nil {
			return q.loginRedirect()
		}
		p.Title, p.View = "Delete your account?", "delete-account"
		p.Secret = q.issue("delete-account", q.deletionOwner(), q.Now)
		if err := p.accountCounts(); err != nil {
			return err
		}
	case "/about":
		p.View, p.Title = "about", "About"
	case "/recover":
		if q.User != nil {
			return q.redirect("/account")
		}
		if q.BotName() == "" {
			return missing()
		}
		p.Title, p.View = "Recover your account", "recover"
	case "/join", "/login":
		if q.User != nil {
			return q.redirect("/account")
		}
		p.View, p.Title = "login", "Log in"
		p.Return = localPath(args.Get("next"))
		if path == "/join" {
			p.View, p.Title = "join", "Create an account"
			gifts, err := redis.Int(q.do("GET", q.prefix+"welcome:count"))
			if err != nil && err != redis.ErrNil {
				return err
			}
			p.ShowWelcome = gifts < 1000
			joins, err := redis.Int(q.do("GET", q.prefix+"joins:"+num(q.Now/3600)+":"+q.signupNetwork()))
			if err != nil && err != redis.ErrNil {
				return err
			}
			work := q.puzzle("join", q.CSRF, q.Now, roundsFor("join", joins))
			q.Work = &work
		}
	case "/communities", "/submit", "/anonymous":
		if path == "/submit" && q.User == nil {
			return q.loginRedirect()
		}
		p.View, p.Title = "submit", "Submit a story"
		if path == "/submit" && q.User.Balance < 4 {
			p.View = "message"
			p.Message = "A story costs 4 streetcred. You can earn more by reading and participating."
			break
		}
		p.Sub = args.Get("sub")
		var err error
		if path == "/communities" {
			// Inactivity only affects discovery. Members can still submit a
			// story to any open community and bring it back to this list.
			p.Subs, err = redis.Strings(q.do("ZREVRANGEBYSCORE", q.prefix+"directory", "+inf", "("+num(q.Now-directoryLifetime), "LIMIT", 0, 500))
		} else {
			p.Subs, err = redis.Strings(q.do("ZREVRANGE", q.prefix+"subs", 0, 499))
		}
		if err != nil {
			return err
		}
		slices.Sort(p.Subs)
		if path == "/communities" {
			p.View, p.Title = "communities", "Communities"
			if p.Proposals, err = p.communityRows(""); err != nil {
				return err
			}
		}
		if path == "/anonymous" {
			p.Title = "Submit anonymously"
		}
	case "/account", "/account/streetcred", "/activity", "/saved", "/replies", "/review", "/moderators":
		if q.User == nil {
			return q.loginRedirect()
		}
		switch path {
		case "/account":
			p.View, p.Title = "account", "Account"
			p.Query = args.Get("saved")
			if q.PrivacyOperator() {
				count, err := redis.Int(q.do("ZCARD", q.prefix+"privacy"))
				if err != nil {
					return err
				}
				p.RequestCount = count
			}
			if args.Get("saved") == "links" && q.User.Headline != "" {
				p.Message = "Saved"
			}
			if err := p.loadTransactions(3); err != nil {
				return err
			}
			if q.User.Founder {
				p.Secret = q.issue("transfer", q.User.Name, q.Now)
			}
		case "/saved":
			p.Title, key = "Saved", "saved:"+q.viewer()
		case "/replies":
			p.Title = "Replies"
			if err := p.replies(pageNo, args); err != nil {
				return err
			}
			if pageNo > 1 && len(p.Items) == 0 {
				return q.redirect("/replies?show=" + p.Mode)
			}
		case "/account/streetcred":
			p.View, p.Title = "streetcred", "Streetcred history"
			if err := p.loadTransactions(ledgerLimit); err != nil {
				return err
			}
		case "/activity":
			p.Title, key = "Your posts", "by:"+q.viewer()
		case "/moderators":
			if err := p.moderatorPage(args); err != nil {
				return err
			}
		case "/review":
			if !q.User.Reviewer() {
				return missing()
			}
			p.Title, key = "To check", "check"
			if args.Has("id") {
				if err := p.moderationPreview(args); err != nil {
					return err
				}
				key = ""
			} else if !q.User.Mod || args.Has("sub") {
				p.ScopedReview = true
				p.Sub = args.Get("sub")
				if !args.Has("sub") {
					p.Sub = q.User.Moderates[0]
				}
				if (p.Sub != "" && !validCommunity(p.Sub)) || !q.User.CanModerate(p.Sub) {
					return missing()
				}
				key = "check:" + p.Sub
			}
		}
	default:
		switch {
		case strings.HasPrefix(path, "/item/"):
			id, err := parseID(strings.TrimPrefix(path, "/item/"))
			if err != nil {
				return err
			}
			if err = p.thread(id, args); err != nil {
				return err
			}
			if p.Story.Into != 0 {
				dest := "/item/" + num(p.Story.Into)
				if query := args.Encode(); query != "" {
					dest += "?" + query
				}
				return q.redirect(dest)
			}
		case strings.HasPrefix(path, "/s/"):
			if err := p.community(strings.TrimPrefix(path, "/s/")); err != nil {
				return err
			}
			if p.Sub == "" {
				break
			}
			nominations, err := p.nominations()
			if err != nil {
				return err
			}
			p.NominationCount = len(nominations)
			key = "top:" + p.Sub
			if args.Get("show") == "new" {
				p.Mode, key = "new", "new:"+p.Sub
			}
		case strings.HasPrefix(path, "/u/"):
			name := strings.TrimPrefix(path, "/u/")
			user, err := q.lookup(name)
			if err != nil {
				return err
			}
			p.Profile, p.Title, key = user, name, "by:"+name
		default:
			return missing()
		}
	}
	if key != "" {
		if err := p.feed(key, pageNo); err != nil {
			return err
		}
	}
	if path == "/review" && len(p.Items) > 0 {
		if err := p.reportCounts(p.Items); err != nil {
			return err
		}
	}
	if q.User != nil && (p.View == "communities" || p.View == "unclaimed") {
		p.Secret = q.issue("propose", q.CSRF, q.Now)
	}
	// Show the gift after signup, never alongside the private access key.
	if q.User != nil && q.User.WelcomePending && q.r.Method == "GET" && (p.View == "feed" || p.View == "thread") {
		shown, err := redis.Bool(q.do("HDEL", q.prefix+"u:"+q.viewer(), "welcome_pending"))
		if err != nil {
			return err
		}
		p.ShowWelcome = shown
	}
	return q.render(200, p)
}

func (q *request) loginRedirect() error {
	return q.redirect("/login?next=" + url.QueryEscape(q.r.URL.RequestURI()))
}

func (p *page) paginate(ids []int64, limit int, n int64) []int64 {
	p.pageLinks(len(ids) > limit, n)
	return ids[:min(len(ids), limit)]
}

func (p *page) pageLinks(more bool, n int64) {
	vals := p.r.URL.Query()
	vals.Del("focus")
	if p.Path == "/replies" {
		// Don't switch to Unread on the way back to page one.
		vals.Set("show", p.Mode)
	}
	if n > 1 {
		vals.Set("page", num(n-1))
		p.Prev = p.Path + "?" + vals.Encode()
	}
	if more {
		vals.Set("page", num(n+1))
		p.Next = p.Path + "?" + vals.Encode()
	}
}

// Send the remaining lifetime, so an already open tab can retire each
// shortcut without polling or depending on the reader's clock.
func (p *page) FreshSeconds(it *item) int64 {
	return it.Time + 10*60 - p.Now
}

func (p *page) feed(key string, n int64) error {
	start := (n - 1) * feedSize
	var ids []int64
	var err error
	switch {
	case key == "top" || strings.HasPrefix(key, "top:"):
		ids, err = p.topIDs(key, start)
	case key == "check" || strings.HasPrefix(key, "check:"):
		ids, err = redis.Int64s(p.do("ZRANGE", p.prefix+key, start, start+feedSize))
	default:
		if err := p.refreshTop(key); err != nil {
			return err
		}
		ids, err = redis.Int64s(p.do("ZREVRANGE", p.prefix+key, start, start+feedSize))
	}
	if err != nil {
		return err
	}
	ids = p.paginate(ids, feedSize, n)
	p.Items, err = p.items(ids, p.viewer())
	if err != nil {
		return err
	}
	p.Items = liveItems(p.Items)
	// Give a newly published link a chance even on a busy front page.
	if key == "top" && n == 1 {
		recent, err := redis.Int64s(p.do("ZREVRANGE", p.prefix+"new", 0, 1))
		if err != nil {
			return err
		}
		for _, id := range recent {
			inView := false
			for i, it := range p.Items {
				if it.ID == id && i < 6 {
					inView = true
				}
			}
			if inView {
				continue
			}
			it, err := p.get(id, p.viewer())
			if err != nil {
				return err
			}
			if it.Status == "live" && p.FreshSeconds(it) > 0 && it.Score >= 0 {
				p.Fresh = append(p.Fresh, it)
			}
		}
	}
	return p.sources(false)
}

// Only the nested thread view keeps tombstones for hidden parents.
func liveItems(items []*item) []*item {
	out := items[:0]
	for _, it := range items {
		if it.Status == "live" {
			out = append(out, it)
		}
	}
	return out
}

// Collect references before loading bodies. An inbox page needs both the
// story title and the direct parent, often shared by several replies.
func (p *page) sources(parent bool) error {
	byID := map[int64]*item{}
	// Newest already has most parents. Only fetch missing context, e.g.
	// for a reply whose parent predates the "Since last visit" boundary.
	if parent {
		byID[p.Story.ID] = p.Story
		for _, it := range p.Items {
			byID[it.ID] = it
		}
	}
	var ids []int64
	add := func(id int64) {
		if _, ok := byID[id]; !ok {
			ids = append(ids, id)
			byID[id] = nil
		}
	}
	inbox := p.Path == "/replies"
	for _, it := range p.Items {
		if it.Story() {
			continue
		}
		if !parent {
			add(it.Root)
		}
		if parent || inbox {
			add(it.Parent)
		}
	}
	for batch := range slices.Chunk(ids, commentBatch) {
		items, err := p.items(batch, "")
		if err != nil {
			return err
		}
		for _, it := range items {
			byID[it.ID] = it
		}
	}
	for _, it := range p.Items {
		if it.Story() {
			continue
		}
		if parent {
			it.Source = byID[it.Parent]
		} else {
			it.Source = byID[it.Root]
		}
		if inbox && it.Parent != it.Root {
			it.InReplyTo = byID[it.Parent]
		}
	}
	return nil
}

func (p *page) thread(id int64, args url.Values) error {
	root, err := p.get(id, p.viewer())
	if err != nil {
		return err
	}
	if root.Story() && root.Into != 0 {
		p.Story = root
		return nil
	}
	if !root.Story() || (root.Status != "live" && root.Status != "discussion") {
		return missing()
	}
	p.View, p.Title, p.Story = "thread", root.Title, root
	if err := p.loadPins(root, false); err != nil {
		return err
	}
	p.Closed = root.Status == "discussion" || p.PinID == 0 && p.Now-root.Time >= 14*86400
	key := p.prefix + "thread:" + num(id)
	p.Latest, err = redis.Int64(p.do("GET", p.prefix+"published"))
	if err != nil && err != redis.ErrNil {
		return err
	}
	// Keep old ?page= links working and reject anchors in other stories.
	var focus int64
	if raw := args.Get("focus"); raw != "" {
		focus, err = parseID(raw)
		if err != nil {
			return err
		}
		if _, err := redis.Int64(p.do("ZRANK", key, focus)); err == redis.ErrNil {
			return missing()
		} else if err != nil {
			return err
		}
	}
	if args.Get("show") == "new" {
		p.Mode = "new"
		p.Since = number(args.Get("since"))
		if p.Since < 0 {
			return missing()
		}
	}

	// One document, bounded Redis pipelines. The publication sequence
	// freezes the upper bound even if replies keep arriving as we read.
	for after := p.Since; after < p.Latest; {
		if err := p.r.Context().Err(); err != nil {
			return err
		}
		ids, err := redis.Int64s(p.do("ZRANGEBYSCORE", key, "("+num(after), p.Latest, "LIMIT", 0, commentBatch))
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		batch, err := p.items(ids, p.viewer())
		if err != nil {
			return err
		}
		p.Items = append(p.Items, batch...)
		if len(ids) < commentBatch {
			break
		}
		after = batch[len(batch)-1].Seq
	}
	if p.Mode == "new" {
		slices.Reverse(p.Items)
		p.Items = liveItems(p.Items)
		return p.sources(true)
	}
	p.Items, p.Target = branches(p.Items, p.Now, focus)
	return nil
}

// Give late replies a chance to be seen even before their first vote.
// Decaying a negative score would reward it for getting older, so keep
// downvoted comments below the others in net score order.
func commentRank(score int, ageSeconds int64) float64 {
	if score < 0 {
		return float64(score)
	}
	hours := float64(max(0, ageSeconds)) / 3600
	return (float64(score) + 1) / math.Pow(hours+24, 1.2)
}

func (it *item) deletedLeaf() bool {
	return it.Status == "deleted" && len(it.Children) == 0
}

// Assemble the entire tree before sorting siblings. A child can be
// hundreds of replies away from its parent in publication order.
func branches(items []*item, now, focus int64) (roots []*item, deletedTarget *item) {
	byID := make(map[int64]*item, len(items))
	for _, it := range items {
		byID[it.ID] = it
		if parent := byID[it.Parent]; parent != nil {
			parent.Children = append(parent.Children, it)
		} else {
			roots = append(roots, it)
		}
	}
	sortGroup := func(group []*item) []*item {
		group = slices.DeleteFunc(group, (*item).deletedLeaf)
		if len(group) < 2 {
			return group
		}
		// Use a single clock for the whole discussion and evaluate the
		// power once per comment. Exact ties keep publication order.
		for _, it := range group {
			it.rank = commentRank(it.Score, now-it.Time)
		}
		slices.SortStableFunc(group, func(a, b *item) int {
			return cmp.Compare(b.rank, a.rank)
		})
		return group
	}
	// Children follow parents in publication order. Work backwards so
	// deleting the last reply also removes any now-empty ancestors.
	for _, it := range slices.Backward(items) {
		it.Children = sortGroup(it.Children)
	}
	roots = sortGroup(roots)
	for i, root := range roots {
		if i+1 == len(roots) {
			break
		}
		stack := []*item{root}
		for len(stack) > 0 {
			it := stack[0]
			stack = append(stack[1:], it.Children...)
			it.Next = roots[i+1].ID
		}
	}
	// An old permalink still needs a destination outside the discussion.
	if it := byID[focus]; it != nil && it.deletedLeaf() {
		deletedTarget = it
	}
	return roots, deletedTarget
}
