package main

import (
	"bytes"
	"html/template"
	"net/url"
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

func (b *markup) voteForm(r row, formID template.HTML) {
	b.put(`<form method="post" action="/vote" data-inline`)
	if formID != "" {
		b.put(` id="`, formID, `"`)
	}
	b.put(`>`)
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
		b.voteForm(r, "")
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

func (b *markup) bookmark(r row) {
	if r.User == nil {
		b.put(`<a class="bookmark" href="/login?next=`, escaped(url.QueryEscape(r.Return)),
			`" title="Log in to save" aria-label="Log in to save">`, icon("save"), `</a>`)
		return
	}
	b.voteForm(r, "")
	if r.Item.Saved {
		b.put(`<button class="bookmark marked" name="action" value="save" aria-label="Remove bookmark" title="Remove bookmark">`, icon("saved"))
	} else {
		b.put(`<button class="bookmark " name="action" value="save" aria-label="Save" title="Save">`, icon("save"))
	}
	b.put(`</button></form>`)
}

func (b *markup) saveShare(r row) {
	b.put(`<div class="save-share">`)
	b.bookmark(r)
	if r.View == "thread" {
		label := "Share comment"
		if r.Item.Story() {
			label = "Share story"
		}
		b.put(`<button type="button" class="share" data-share="`, escaped(r.DiscussionLink(r.Item)), `" aria-label="`, escaped(label),
			`" title="`, escaped(label), `" aria-controls="share-menu" aria-expanded="false" disabled>`, icon("share"), `</button>`)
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
	if r.CanDelete() {
		b.put(`<a href="/delete?id=`, decimal(r.Item.ID), `">Delete</a>`)
	}
}

func (b *markup) reportButton(it *item) {
	if it.Reported {
		b.put(`<span>Reported</span>`)
		return
	}
	b.put(`<button name="action" value="report" data-version="`, decimal(it.Version),
		`" aria-haspopup="dialog" title="Choose a reason to report this `)
	if it.Story() {
		b.put("story")
	} else {
		b.put("comment")
	}
	b.put(`">Report</button>`)
}

// Share the fixed button markup across comments. The form ID and count
// are added when rendering each comment.
type reactionArt struct {
	icon                                       template.HTML
	countButtonStart, selectedCountButtonStart template.HTML
	pickerButton, selectedPickerButton         template.HTML
}

var reactionIcons = func() map[string]reactionArt {
	art := make(map[string]reactionArt)
	for _, opt := range (&item{}).Reactions() {
		name, label := escaped(opt.Name), escaped(opt.Label)
		icon := `<svg class="reaction-icon" aria-hidden="true" viewBox="0 0 16 16"><use href="/static/reactions.svg?v=3#` + name + `"></use></svg>`
		start := `<button name="action" value="` + name + `" aria-pressed="`
		buttonStart, selectedButtonStart := start+`false"`, start+`true"`
		end := label + `">` + icon + `<span>` + label + `</span>`
		art[opt.Name] = reactionArt{
			icon:                     icon,
			countButtonStart:         buttonStart,
			selectedCountButtonStart: selectedButtonStart,
			pickerButton:             buttonStart + ` title="` + end,
			selectedPickerButton:     selectedButtonStart + ` title="Remove ` + end,
		}
	}
	return art
}()

func (b *markup) reactionPicker(it *item) {
	selected := it.SelectedReaction()
	b.put(`<details class="reaction-picker" name="reactions"><summary data-tip="`)
	if selected.Name != "" {
		b.put(`Change or remove" aria-label="React · You chose `, escaped(selected.Label))
	} else {
		b.put(`React for free" aria-label="React`)
	}
	b.put(`">`, icon("react"))
	b.put(` <span>React</span></summary>
  <div class="reaction-options" role="group" aria-label="Comment reactions">`)
	for _, opt := range it.Reactions() {
		art := reactionIcons[opt.Name]
		if opt.Name == selected.Name {
			b.put(art.selectedPickerButton)
		} else {
			b.put(art.pickerButton)
		}
		if opt.Count != 0 {
			b.put(`<b>`, decimal(int64(opt.Count)), `</b>`)
		}
		b.put(`</button>`)
	}
	b.put(`</div></details>`)
}

func (b *markup) reactionCounts(it *item, formID template.HTML) {
	if it.ReactionCount() == 0 {
		return
	}
	b.put(`<span class="reaction-counts" role="group" aria-label="Reactions">`)
	for _, opt := range it.Reactions() {
		if opt.Count == 0 {
			continue
		}
		mine := opt.Name == it.Reaction
		art := reactionIcons[opt.Name]
		if formID == "" {
			b.put(`<span role="img"`)
		} else {
			start := art.countButtonStart
			if mine {
				start = art.selectedCountButtonStart
			}
			// Older app.js versions move the counts outside the form after a vote.
			b.put(start, ` form="`, formID, `"`)
		}
		label, count := escaped(opt.Label), decimal(int64(opt.Count))
		if mine {
			b.put(` class="mine" data-tip="`, label, ` · yours"`)
		} else {
			b.put(` data-tip="`, label, `"`)
		}
		b.put(` aria-label="`, label, ", ", count)
		if mine {
			b.put(`, including yours`)
		}
		b.put(`">`, art.icon, count)
		if formID != "" {
			b.put(`</button>`)
		} else {
			b.put(`</span>`)
		}
	}
	b.put(`</span>`)
}

func (b *markup) reactions(r row) {
	it := r.Item
	b.put(`<div class="actions">`)
	if r.User != nil && r.User.Name != it.Author {
		canReact := r.CanReact()
		var formID template.HTML
		if canReact && it.ReactionCount() != 0 {
			formID = "reactions-" + decimal(it.ID)
		}
		b.voteForm(r, formID)
		b.reactionCounts(it, formID)
		if canReact {
			b.reactionPicker(it)
		}
		b.reportButton(it)
		b.put(`</form>`)
	} else {
		b.reactionCounts(it, "")
	}
	b.put(`</div>`)
}

// Small fragments also used outside a discussion by html/template.
func (r row) ScoreHTML() template.HTML     { var b markup; b.score(r); return b.html() }
func (r row) SaveShareHTML() template.HTML { var b markup; b.saveShare(r); return b.html() }
func (r row) BookmarkHTML() template.HTML  { var b markup; b.bookmark(r); return b.html() }
func (r row) ReactionHTML() template.HTML  { var b markup; b.reactions(r); return b.html() }
func (r row) AuthorActions() template.HTML { var b markup; b.authorActions(r); return b.html() }
func (r row) VoteFields() template.HTML    { var b markup; b.voteFields(r); return b.html() }
func (r row) ReportButton() template.HTML  { var b markup; b.reportButton(r.Item); return b.html() }
