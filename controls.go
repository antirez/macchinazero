package main

import (
	"bytes"
	"cmp"
	"html/template"
	"net/url"
	"slices"
)

// Keep the controls shared by stories, comments and inline vote responses.
// put accepts literals and typed HTML only. Use escaped for dynamic
// text in text nodes and double-quoted attributes. Links use fixed local
// routes with separately encoded parameters. User-supplied URLs stay in
// html/template or the Markdown formatter.
type markup struct{ bytes.Buffer }

func (b *markup) put(parts ...template.HTML) {
	for _, part := range parts {
		b.WriteString(string(part))
	}
}

func escaped(s string) template.HTML  { return template.HTML(template.HTMLEscapeString(s)) }
func decimal(n int64) template.HTML   { return template.HTML(num(n)) }
func (b *markup) html() template.HTML { return template.HTML(b.String()) }

func (b *markup) voteFields(r row) {
	b.put(`<input type="hidden" name="csrf" value="`, escaped(r.CSRF), `"><input type="hidden" name="id" value="`,
		decimal(r.Item.ID), `"><input type="hidden" name="next" value="`, escaped(r.Return), `">`)
}

func (b *markup) voteForm(r row) {
	b.put(`<form method="post" action="/vote" data-inline>`)
	b.voteFields(r)
}

func (b *markup) disabledUp() {
	b.put(`<button type="button" disabled aria-label="Upvote">`, icon("up"), `</button>`)
}

func (b *markup) disabledDown() {
	b.put(`<button type="button" disabled class="down-arrow" aria-label="Downvote">`, icon("down"), `</button>`)
}

func (b *markup) score(r row) {
	it := r.Item
	b.put(`<div class="score `, escaped(it.Vote), `">`)
	switch {
	case it.Status != "live" || r.ownsItem():
		b.disabledUp()
		b.disabledDown()
	case !it.Undo && (r.VotingClosed() || it.Vote != ""):
		if r.VotingClosed() {
			b.put(`<span title="Voting is closed">`)
		} else {
			b.put(`<span>`)
		}
		if it.Vote == "down" {
			b.put(icon("down"))
		} else {
			b.put(icon("up"))
		}
		b.put(`</span>`)
	case r.User == nil:
		next := url.QueryEscape(r.Return)
		b.put(`<a href="/login?next=`, escaped(next), `" title="Log in to upvote" aria-label="Log in to upvote">`, icon("up"),
			`</a><a class="down-arrow" href="/login?next=`, escaped(next),
			`" title="Log in to downvote" aria-label="Log in to downvote">`, icon("down"), `</a>`)
	default:
		b.voteForm(r)
		if it.Undo {
			b.put(`<button name="action" value="undo" aria-label="Undo vote for a refund of `, decimal(it.VoteCost),
				` streetcred" data-tip="Undo · refund `, decimal(it.VoteCost), `">`, icon(it.Vote))
		} else {
			b.put(`<button name="action" value="up" aria-label="Upvote for 2 streetcred" data-tip="Upvote · 2 streetcred">`, icon("up"))
			cost := int64(it.DownvoteCost())
			b.put(`</button><button name="action" class="down-arrow" value="down" data-cost="`, decimal(cost),
				`" aria-label="Downvote for `, decimal(cost), ` streetcred" data-tip="Downvote · `, decimal(cost), ` streetcred">`,
				icon("down"))
		}
		b.put(`</button></form>`)
	}
	switch it.Vote {
	case "up":
		b.disabledDown()
	case "down":
		b.disabledUp()
	}
	b.put(`<b>`, decimal(int64(it.Score)), `</b></div>`)
}

// Keep the native titles on stories. Comment actions use the same hints as votes.
func (b *markup) actionLabel(it *item, label string) {
	text := escaped(label)
	b.put(` aria-label="`, text)
	if it.Story() {
		b.put(`" title="`, text, `"`)
	} else {
		b.put(`" data-tip="`, text, `"`)
	}
}

func (b *markup) bookmark(r row) {
	if r.User == nil {
		b.put(`<a class="bookmark" href="/login?next=`, escaped(url.QueryEscape(r.Return)), `"`)
		b.actionLabel(r.Item, "Log in to save")
		b.put(`>`, icon("save"), `</a>`)
		return
	}
	if r.Item.Saved {
		b.put(`<button class="bookmark marked" name="action" value="save"`)
		b.actionLabel(r.Item, "Remove bookmark")
		b.put(`>`, icon("saved"))
	} else {
		b.put(`<button class="bookmark" name="action" value="save"`)
		b.actionLabel(r.Item, "Save")
		b.put(`>`, icon("save"))
	}
	b.put(`</button>`)
}

func (b *markup) saveShare(r row) {
	b.put(`<div class="save-share">`)
	if r.Item.Story() && r.User != nil {
		b.voteForm(r)
		b.bookmark(r)
		b.put(`</form>`)
	} else {
		b.bookmark(r)
	}
	if r.View == "thread" {
		b.put(`<button type="button" class="share" data-share="`, escaped(r.DiscussionLink(r.Item)), `"`)
		b.actionLabel(r.Item, "Share")
		b.put(` aria-controls="share-menu" aria-expanded="false">`, icon("share"), `</button>`)
	}
	b.put(`</div>`)
}

func (b *markup) authorActions(r row) {
	if r.Item.Version != 0 {
		b.put(`<span>edited</span>`)
	}
	if r.CanEdit() {
		b.put(`<a href="/edit?id=`, decimal(r.Item.ID), `">Edit`)
		if r.Item.Story() {
			b.put(` story`)
		}
		b.put(`</a>`)
	}
	if r.CanAnonymize() {
		b.put(`<a href="/anonymize?id=`, decimal(r.Item.ID), `">Remove my name</a>`)
	}
	if r.CanDelete() {
		b.put(`<a href="/delete?id=`, decimal(r.Item.ID), `">Delete</a>`)
	}
}

func (b *markup) reportButton(it *item) {
	if it.Reported {
		b.put(`<span class="report-status">Reported</span>`)
		return
	}
	b.put(`<button name="action" value="report" data-version="`, decimal(it.Version),
		`" aria-haspopup="dialog">Report</button>`)
}

// A reaction's artwork, labels and button attributes are fixed. Only
// the pressed state and (optional) count vary from one comment to another.
type reactionArt struct {
	icon, button, selected template.HTML
}

var reactionIcons = func() map[string]reactionArt {
	art := make(map[string]reactionArt)
	for _, opt := range (&item{}).Reactions() {
		name, label := escaped(opt.Name), escaped(opt.Label)
		icon := `<svg class="reaction-icon" aria-hidden="true" viewBox="0 0 16 16"><use href="/static/reactions.svg?v=3#` + name + `"></use></svg>`
		start := `<button name="action" value="` + name
		end := label + `">` + icon + `<span>` + label + `</span>`
		art[opt.Name] = reactionArt{
			icon:     icon,
			button:   start + `" aria-pressed="false" title="` + end,
			selected: start + `" aria-pressed="true" title="Remove ` + end,
		}
	}
	return art
}()

func (b *markup) reactionPicker(it *item, hasReactions bool) {
	selected := it.SelectedReaction()
	b.put(`<details class="reaction-picker" name="reactions"><summary aria-label="React`)
	if selected.Name != "" {
		b.put(` · You chose `, escaped(selected.Label))
	}
	if hasReactions {
		b.put(`">`, icon("react+"))
	} else {
		b.put(`">`, icon("react"), ` <span>React</span>`)
	}
	b.put(`</summary>
  <div class="reaction-options" role="group" aria-label="Comment reactions">`)
	for _, opt := range it.Reactions() {
		art := reactionIcons[opt.Name]
		if opt.Name == selected.Name {
			b.put(art.selected)
		} else {
			b.put(art.button)
		}
		if opt.Count != 0 {
			b.put(`<b>`, decimal(int64(opt.Count)), `</b>`)
		}
		b.put(`</button>`)
	}
	b.put(`</div></details>`)
}

func (b *markup) reactionCount(opt reaction, mine bool) {
	label, n := escaped(opt.Label), decimal(int64(opt.Count))
	b.put(`<span role="img"`)
	if mine {
		b.put(` class="mine" data-tip="`, label, ` · yours" aria-label="`, label, ", ", n, ", including yours")
	} else {
		b.put(` data-tip="`, label, `" aria-label="`, label, ", ", n)
	}
	b.put(`">`, reactionIcons[opt.Name].icon, n, `</span>`)
}

func (b *markup) reactions(r row) {
	it := r.Item
	hasReactions := it.ReactionCount() > 0
	b.put(`<div class="reactions">`)
	if hasReactions {
		opts := it.Reactions()
		slices.SortStableFunc(opts[:], func(a, b reaction) int { return cmp.Compare(b.Count, a.Count) })
		b.put(`<span class="reaction-counts" role="group" aria-label="Reactions">`)
		for _, opt := range opts {
			if opt.Count == 0 {
				break
			}
			b.reactionCount(opt, opt.Name == it.Reaction)
		}
		b.put(`</span>`)
	}
	if r.CanReact() {
		b.voteForm(r)
		b.reactionPicker(it, hasReactions)
		b.put(`</form>`)
	}
	b.put(`</div>`)
}

func (b *markup) commentActions(r row) {
	b.put(`<div class="actions">`)
	if r.User != nil {
		b.voteForm(r)
	}
	b.saveShare(r)
	if r.User != nil {
		if r.User.Name != r.Item.Author {
			b.reportButton(r.Item)
		}
		b.put(`</form>`)
	}
	b.put(`</div>`)
}

// Small fragments also used outside a discussion by html/template.
func (r row) ScoreHTML() template.HTML     { var b markup; b.score(r); return b.html() }
func (r row) SaveShareHTML() template.HTML { var b markup; b.saveShare(r); return b.html() }
func (r row) BookmarkHTML() template.HTML  { var b markup; b.bookmark(r); return b.html() }
func (r row) CommentActionsHTML() template.HTML {
	var b markup
	b.reactions(r)
	b.commentActions(r)
	return b.html()
}
func (r row) AuthorActions() template.HTML { var b markup; b.authorActions(r); return b.html() }
func (r row) VoteFields() template.HTML    { var b markup; b.voteFields(r); return b.html() }
func (r row) ReportButton() template.HTML  { var b markup; b.reportButton(r.Item); return b.html() }
