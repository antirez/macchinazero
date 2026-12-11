package main

import (
	"net/url"
	"sort"
	"strings"

	"github.com/gomodule/redigo/redis"
)

const (
	feedSize   = 25
	threadSize = 100
)

type page struct {
	Board           *moderatorList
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
	if pageNo > 10000 {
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
		p.Subs, err = redis.Strings(q.do("ZREVRANGE", q.prefix+"subs", 0, 499))
		if err != nil {
			return err
		}
		sort.Strings(p.Subs)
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
			if err = p.thread(id, pageNo, args); err != nil {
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
	if len(ids) > limit {
		vals.Set("page", num(n+1))
		p.Next = p.Path + "?" + vals.Encode()
		ids = ids[:limit]
	}
	return ids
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
	items, err := p.items(ids, "")
	if err != nil {
		return err
	}
	for _, it := range items {
		byID[it.ID] = it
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

func (p *page) thread(id, n int64, args url.Values) error {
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
	// A permalink always locates its chronological page, including in
	// threads that have grown since the link was copied.
	if raw := args.Get("focus"); raw != "" {
		focus, err := parseID(raw)
		if err != nil {
			return err
		}
		rank, err := redis.Int64(p.do("ZRANK", key, focus))
		if err == redis.ErrNil {
			return missing()
		}
		if err != nil {
			return err
		}
		n = 1 + rank/threadSize
	}
	start := (n - 1) * threadSize
	var ids []int64
	if args.Get("show") == "new" {
		p.Mode = "new"
		p.Since = number(args.Get("since"))
		if p.Since < 0 {
			return missing()
		}
		ids, err = redis.Int64s(p.do("ZREVRANGEBYSCORE", key, "+inf", "("+num(p.Since), "LIMIT", start, threadSize+1))
	} else {
		ids, err = redis.Int64s(p.do("ZRANGE", key, start, start+threadSize))
	}
	if err != nil {
		return err
	}
	p.Items, err = p.items(p.paginate(ids, threadSize, n), p.viewer())
	if err != nil {
		return err
	}
	if p.Mode == "new" {
		p.Items = liveItems(p.Items)
		return p.sources(true)
	}
	return p.threadBranches()
}

var nextReplies = script("next_replies")

func (p *page) threadBranches() error {
	byID := make(map[int64]*item, len(p.Items))
	for _, it := range p.Items {
		byID[it.ID] = it
	}
	var missing []int64
	for _, it := range p.Items {
		if _, seen := byID[it.Parent]; !seen && it.Parent != p.Story.ID {
			missing = append(missing, it.Parent)
			byID[it.Parent] = nil
		}
	}
	parents, err := p.items(missing, "")
	if err != nil {
		return err
	}
	nodes := make([]*item, 0, len(parents)+len(p.Items))
	for _, parent := range parents {
		if parent.Root == p.Story.ID && !parent.Story() {
			parent.Continuation = true
			byID[parent.ID] = parent
			nodes = append(nodes, parent)
		}
	}
	nodes = append(nodes, p.Items...)
	if p.Next != "" {
		after := p.Items[len(p.Items)-1].Seq
		if err := p.loadNextReplies(nodes, after); err != nil {
			return err
		}
	}
	p.Items = branches(nodes, byID)
	return nil
}

func branches(nodes []*item, byID map[int64]*item) []*item {
	var roots []*item
	for _, it := range nodes {
		if parent := byID[it.Parent]; parent != nil {
			parent.Children = append(parent.Children, it)
		} else {
			roots = append(roots, it)
		}
	}
	sortGroup := func(group []*item) {
		sort.SliceStable(group, func(i, j int) bool { return group[i].Score > group[j].Score })
	}
	sortGroup(roots)
	for _, it := range nodes {
		sortGroup(it.Children)
	}
	for i, root := range roots {
		if i+1 == len(roots) {
			break
		}
		next := roots[i+1].BranchAnchor()
		stack := []*item{root}
		for len(stack) > 0 {
			it := stack[0]
			stack = append(stack[1:], it.Children...)
			it.NextBranch = next
		}
	}
	return roots
}

func (it *item) BranchAnchor() string {
	if it.Continuation {
		return "continued-" + num(it.ID)
	}
	return "c" + num(it.ID)
}

func (p *page) loadNextReplies(nodes []*item, after int64) error {
	args := redis.Args{}.Add(p.prefix, p.Story.ID, after)
	for _, it := range nodes {
		args = args.Add(it.ID)
	}
	c := p.primary.Get()
	defer c.Close()
	ids, err := redis.Int64s(nextReplies.Do(c, args...))
	if err != nil {
		return err
	}
	for i, id := range ids {
		nodes[i].MoreReplies = id
	}
	return nil
}
