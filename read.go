package main

import (
	"cmp"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gomodule/redigo/redis"
)

const (
	feedSize     = 25
	commentBatch = 100
	threadBatch  = 256
)

type page struct {
	Cards          *cardPage
	CardSummary    *profileCards
	AppealScopes   []string
	OpenAppeals    int
	Board          *moderatorList
	Election       *founderElection
	RoleNotices    []roleNotice
	Invitations    []string
	Creator        string
	Originals      []string
	Server         *serverInfo
	Submission     *content
	Incoming       bool
	Duplicate      *duplicateStory
	Decisions      []moderationEntry
	ScopedReview   bool
	PendingReviews int
	ReviewURL      string
	ReviewCounts   map[string]int
	Notes          []privateNote
	RequestCount   int
	Counts         accountStats
	Founders       []string
	FounderAvatars []string
	Description    string
	Opened         int64
	Followed       []string
	*request
	View, Title, Message     string
	Draft                    string
	Retry                    *postRetry
	Path, Next, Prev, Return string
	Secret, Sub, Mode, Query string
	Items                    []*item
	CommunityStories         []*item
	Transactions             []transaction
	Fresh                    []*item
	Story, Target            *item
	PinID                    int64
	Pin                      *pinSlot
	Profile                  *account
	Subs                     []string
	Directory                []communityEntry
	Proposals                []proposal
	Proposal                 *proposal
	Latest, Since            int64
	Closed, Subscribed       bool
	ManageSubscriptions      bool
	ClosedThreads            map[int64]bool
	UnreadReplies            int
	ShowWelcome              bool
	OfferPasskey             bool
	ConfirmPasskey           bool
	Passkeys                 []passkeyRecord
	Offer                    *keyOffer
}

// Neither manual nor automatic refresh should replay a form submission.
func (p *page) CanReload() bool {
	return p.request != nil && p.r != nil && p.r.Method == http.MethodGet && p.Offer == nil && p.Retry == nil && p.Draft == "" && p.Duplicate == nil
}

// Only offer app refresh on reading pages. Reloading a POST can repeat an
// action, and a fresh GET can lose a draft or an account recovery key.
func (p *page) CanRefresh() bool {
	if !p.CanReload() {
		return false
	}
	switch p.View {
	case "feed", "thread", "communities", "pending", "unclaimed", "account", "streetcred",
		"review", "modlog", "admins", "founders", "server", "about", "privacy":
		return true
	}
	return false
}

// Only idle reading views may reload automatically.
func (p *page) Refreshable() bool {
	if !p.CanReload() {
		return false
	}
	switch p.View {
	case "chat", "feed", "thread", "about", "privacy", "communities", "modlog", "streetcred":
		return true
	}
	return false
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
	key := ""
	switch path {
	case "/updates":
		return q.feedUpdates(args)
	case "/":
		p.Title, key = q.lang.text("title.top"), "top"
	case "/following":
		if q.User == nil {
			return q.loginRedirect()
		}
		p.Title = q.lang.text("title.following")
		if err := p.subscriptions(); err != nil {
			return err
		}
		if err := p.following(); err != nil {
			return err
		}
	case "/new":
		p.Title, key = q.lang.text("title.new"), "new"
	case "/comments":
		p.Title, key = q.lang.text("title.comments"), "comments"
	case "/cards", "/account/cards":
		if q.User == nil {
			return q.loginRedirect()
		}
		if err := p.cardPage(args, pageNo); err != nil {
			return err
		}
	case "/modlog":
		if err := p.moderationLog(pageNo); err != nil {
			return err
		}
	case "/search":
		p.Title, p.Query = q.lang.text("title.search_stories"), strings.TrimSpace(args.Get("q"))
		if p.Query != "" {
			var err error
			key, err = searchKey(p.Query)
			if refusal, ok := err.(*problem); ok && refusal.code == http.StatusBadRequest {
				// Leave the query editable so the reader can correct the filter.
				p.Message = q.lang.problem(refusal.message)
				if q.User != nil {
					if err := p.navigation(); err != nil {
						return err
					}
				}
				return q.render(refusal.code, p)
			}
			if err != nil {
				return err
			}
		}
	case "/edit", "/delete", "/anonymize":
		if q.User == nil {
			return q.loginRedirect()
		}
		if err := p.authorForm(path, args.Get("id")); err != nil {
			return err
		}
		if p.View == "edit-comment" && args.Get("saved") == num(p.Target.Version) {
			p.Message = q.lang.text("notice.saved")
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
		p.Title, p.View = q.lang.text("title.delete_your_account"), "delete-account"
		p.Secret = q.issue("delete-account", q.deletionOwner(), q.Now)
		if err := p.accountCounts(); err != nil {
			return err
		}
	case "/server":
		if err := p.serverInfo(); err != nil {
			return err
		}
	case "/about":
		p.View, p.Title = "about", q.lang.text("title.about")
	case "/recover":
		if q.User != nil {
			return q.redirect("/account")
		}
		if q.BotName() == "" {
			return missing()
		}
		p.Title, p.View = q.lang.text("title.recover_your_account"), "recover"
	case "/join", "/login":
		if q.User != nil {
			return q.redirect("/account")
		}
		p.View, p.Title = "login", q.lang.text("title.log_in")
		p.Return = localPath(args.Get("next"))
		if path == "/join" {
			p.View, p.Title = "join", q.lang.text("title.create_an_account")
			gifts, err := redis.Int(q.do("GET", q.prefix+"welcome:count"))
			if err != nil && err != redis.ErrNil {
				return err
			}
			p.ShowWelcome = gifts < 1000
			joins, err := redis.Int(q.do("GET", q.prefix+"joins:"+q.signupNetwork()))
			if err != nil && err != redis.ErrNil {
				return err
			}
			work := q.puzzle("join", q.CSRF, q.Now, roundsFor("join", joins))
			q.Work = &work
		}
	case "/communities":
		p.View, p.Title = "communities", q.lang.text("title.communities")
		p.Query = strings.TrimSpace(args.Get("q"))
		if p.Query != "" {
			if err := p.searchCommunities(pageNo); err != nil {
				return err
			}
			break
		}
		if err := p.loadDirectory(); err != nil {
			return err
		}
		var err error
		if p.Proposals, err = p.communityRows(""); err != nil {
			return err
		}
	case "/anonymous/comment":
		if err := p.anonymousComment(args.Get("parent")); err != nil {
			return err
		}
	case "/submit", "/anonymous", "/share":
		var sub string
		if path == "/share" {
			p.sharedLink(args)
		} else {
			var err error
			sub, err = q.postingCommunity(nil)
			if err != nil {
				return err
			}
		}
		p.View, p.Sub = "submit", sub
		where := communityLabel(sub)
		p.Title = q.lang.text("title.submit_to", where)
		if path == "/anonymous" {
			p.Title = q.lang.text("title.submit_anonymously_to", where)
		} else if q.User == nil {
			p.View, p.Title = "login", q.lang.text("title.log_in_to_submit_to", where)
		}
	case "/moderators":
		target := url.URL{Path: "/admins", RawQuery: q.r.URL.RawQuery}
		http.Redirect(q.w, q.r, target.String(), http.StatusPermanentRedirect)
		return nil
	case "/account", "/account/streetcred", "/activity", "/saved", "/replies", "/review", "/admins", "/founders":
		if q.User == nil {
			return q.loginRedirect()
		}
		switch path {
		case "/account":
			p.View, p.Title = "account", q.lang.text("title.account")
			p.Query = args.Get("saved")
			if q.PrivacyOperator() {
				count, err := redis.Int(q.do("ZCARD", q.prefix+"privacy"))
				if err != nil {
					return err
				}
				p.RequestCount = count
			}
			if args.Get("saved") == "links" && q.User.Headline != "" {
				p.Message = q.lang.text("notice.saved")
			}
			if err := p.loadTransactions(3); err != nil {
				return err
			}
			if q.User.Founder {
				p.Secret = q.issue("transfer", q.User.Name, q.Now)
			}
		case "/saved":
			p.Title, key = q.lang.text("title.saved"), "saved:"+q.viewer()
		case "/replies":
			p.Title = q.lang.text("title.replies")
			if err := p.replies(pageNo, args); err != nil {
				return err
			}
			if pageNo > 1 && len(p.Items) == 0 {
				if p.ManageSubscriptions {
					return q.redirect("/replies?show=subscribed&manage=1")
				}
				return q.redirect("/replies?show=" + p.Mode)
			}
		case "/account/streetcred":
			p.View, p.Title = "streetcred", q.lang.text("title.streetcred_history")
			if err := p.transactionPage(number(args.Get("from"))); err != nil {
				return err
			}
			if p.Prev != "" && len(p.Transactions) == 0 {
				// All entries on a bookmarked page have since aged out.
				return q.redirect(path)
			}
		case "/activity":
			p.Title, key = q.lang.text("account.contributions"), "by:"+q.viewer()
		case "/admins":
			if err := p.moderatorPage(args); err != nil {
				return p.roleError(err)
			}
		case "/founders":
			if err := p.founderPage(args); err != nil {
				return p.roleError(err)
			}
		case "/review":
			if !q.User.Reviewer() {
				return missing()
			}
			p.View, p.Title, key = "review", q.lang.text("title.review_reports"), "check"
			if args.Has("id") {
				if err := p.moderationPreview(args); err != nil {
					if p.View == "moderate" && p.Story.Story() && args.Has("target") {
						return p.mergeError(err)
					}
					return err
				}
				key = ""
			} else if !q.User.HomeModerator() || args.Has("sub") {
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
			id, err := parseStoryPath(path)
			if err != nil {
				return err
			}
			query, err := threadQuery(args)
			if err != nil {
				return err
			}
			root, err := q.get(id, q.viewer())
			if err != nil {
				return err
			}
			if root.Story() && root.Into != 0 {
				return q.redirect("/item/" + num(root.Into) + query)
			}
			if !root.Story() || (root.Status != "live" && root.Status != "discussion") {
				return missing()
			}
			// A title may change again. Redirect before loading the replies,
			// and only render (and cache) the current path.
			if canonical := root.Permalink(); path != canonical {
				http.Redirect(q.w, q.r, canonical+query, http.StatusFound)
				return nil
			}
			p.Return = root.Link() + query
			if err = p.thread(root, args); err != nil {
				return err
			}
		case strings.HasPrefix(path, "/s/"):
			if err := p.community(strings.TrimPrefix(path, "/s/")); err != nil {
				return err
			}
			if p.Sub == "" {
				break
			}
			switch args.Get("show") {
			case "new":
				p.Mode, p.Title, key = "new", q.lang.text("title.community_new", p.Title), "new:"+p.Sub
			case "comments":
				p.Mode, p.Title, key = "comments", q.lang.text("title.community_comments", p.Title), "comments:"+p.Sub
			default:
				key = "top:" + p.Sub
			}
		case strings.HasPrefix(path, "/u/"):
			name := strings.TrimPrefix(path, "/u/")
			user, err := q.lookup(name)
			if err != nil {
				if e, ok := err.(*problem); !ok || e.code != http.StatusNotFound || !q.User.HomeModerator() || !username.MatchString(name) {
					return err
				}
				retired, lookupErr := q.retiredUsername(name)
				if lookupErr != nil {
					return lookupErr
				}
				if !retired {
					return err
				}
				p.View, p.Title = "deleted-profile", q.lang.text("title.deleted_profile")
				p.Message = q.lang.text("profile.deleted_notice", name)
				return q.render(http.StatusNotFound, p)
			}
			p.Profile, p.Title, key = user, name, "by:"+name
			if err := p.profileCards(args); err != nil {
				return err
			}
			switch args.Get("show") {
			case "stories":
				p.Mode, p.Title, key = "stories", q.lang.text("title.stories_by", name), "by-stories:"+name
			case "comments":
				p.Mode, p.Title, key = "comments", q.lang.text("title.comments_by", name), "by-comments:"+name
			}
		default:
			return missing()
		}
	}
	if key != "" {
		if err := p.feed(key, pageNo); err != nil {
			return err
		}
	}
	if p.View == "review" && len(p.Items) > 0 {
		if err := p.reportCounts(p.Items); err != nil {
			return err
		}
	}
	if q.User != nil && (p.View == "communities" || p.View == "unclaimed") {
		p.Secret = q.issue("propose", q.CSRF, q.Now)
	}
	// Show the optional setup link once, including for members without a welcome gift.
	if q.User != nil && q.User.offerPasskey && q.r.Method == "GET" && p.View == "feed" {
		offered, err := redis.Bool(q.do("HDEL", q.prefix+"u:"+q.viewer(), "passkey_offer"))
		if err != nil {
			return err
		}
		p.OfferPasskey = offered && q.passkeys != nil && !q.User.HasPasskeys
	}
	// Show the gift after signup, never alongside the private access key.
	if q.User != nil && q.User.WelcomePending && q.r.Method == "GET" && (p.View == "feed" || p.View == "thread" || p.View == "review") {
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
	viewer := p.viewer()
	var ids []int64
	var err error
	switch {
	case key == "top" || strings.HasPrefix(key, "top:"):
		ids, err = p.topIDs(key, start)
	case p.View == "review":
		viewer = "" // The queue needs no personal votes, reactions or bookmarks.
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
	p.Items, err = p.items(ids, viewer)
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
			if it.Status == "live" && !it.OffTop && p.FreshSeconds(it) > 0 && it.Score >= 0 {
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
	inbox := p.Path == "/replies" && p.Mode != "comments"
	viewer := ""
	if inbox {
		viewer = p.viewer() // Parent comments now have their normal controls.
	}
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
		items, err := p.items(batch, viewer)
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
	}
	if inbox {
		p.groupReplies(byID)
	}
	if p.Path == "/replies" {
		return p.checkReplyDeadlines(byID)
	}
	return nil
}

// The pass form needs only its parent and story. The publish script
// rechecks both and the deadline before spending the pass.
func (p *page) anonymousComment(raw string) error {
	id, err := parseID(raw)
	if err != nil {
		return err
	}
	parent, err := p.get(id, "")
	if err != nil {
		return err
	}
	if parent.Status != "live" {
		return missing()
	}
	p.View, p.Title, p.Target = "anonymous-comment", p.lang.text("title.anonymous_comment"), parent
	root := parent
	if !parent.Story() {
		p.Title = p.lang.text("title.anonymous_reply")
		root, err = p.get(parent.Root, "")
		if err != nil {
			return err
		}
		if !root.Story() || root.Status != "live" {
			return missing()
		}
	}
	if err := p.discussion(root); err != nil {
		return err
	}
	if p.Closed {
		return bad("This discussion is closed.")
	}
	return nil
}

func (p *page) discussion(root *item) error {
	p.Story = root
	if err := p.loadPins(root, false); err != nil {
		return err
	}
	p.Closed = root.Status == "discussion" || p.PinID == 0 && p.Now-root.Time >= 14*86400
	return nil
}

func (p *page) thread(root *item, args url.Values) error {
	if err := p.communityHeader(root.Sub); err != nil {
		return err
	}
	p.View, p.Title = "thread", p.lang.storyTitle(root)
	if err := p.discussion(root); err != nil {
		return err
	}
	if receipt := p.cookie("duplicate"); receipt != "" && p.r.Method == "GET" {
		if err := p.readDuplicate(receipt); err != nil {
			return err
		}
	}
	if p.User != nil && root.Author != p.viewer() {
		_, err := redis.Int64(p.do("ZSCORE", p.prefix+"subscriptions:"+p.viewer(), root.ID))
		if err != nil && err != redis.ErrNil {
			return err
		}
		p.Subscribed = err == nil
	}
	key := p.prefix + "thread:" + num(root.ID)
	var err error
	p.Latest, err = redis.Int64(p.do("GET", p.prefix+"published"))
	if err != nil && err != redis.ErrNil {
		return err
	}
	// Legacy links and missing fragments ask the server about one comment.
	// Check membership before disclosing a deletion in this discussion.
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
		ids, err := redis.Int64s(p.do("ZRANGEBYSCORE", key, "("+num(after), p.Latest, "LIMIT", 0, threadBatch))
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
		if len(ids) < threadBatch {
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

// Reactions count only when ordering siblings. Keep the displayed vote
// score intact and give new comments a one-point head start.
func (it *item) commentRank(now int64) float64 {
	score := float64(it.Score) + float64(it.Love+it.Fun+it.Insightful+it.Thanks)/4
	// Decaying a negative score would reward it for getting older.
	if score < 0 {
		return score
	}
	hours := float64(max(0, now-it.Time)) / 3600
	return (score + 1) / math.Pow(hours+24, 1.2)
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
			// A reply must not disclose the author behind a tombstone.
			if parent.Status == "live" {
				it.ParentAuthor = parent.Byline()
			}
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
			it.rank = it.commentRank(now)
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
		// A reader can collapse a branch before its replies arrive.
		for _, child := range it.Children {
			it.descendants += 1 + child.descendants
		}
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
