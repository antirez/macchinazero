package main

import (
	"html/template"
	"io"
	"net/url"
	"strings"
)

// The outer document uses html/template. For the unpaginated part, keep
// one scratch buffer per request and emit each row before its children.
// In particular, never build a string for an entire subtree.
type commentWriter struct {
	markup
	authors         map[authorKey]template.HTML
	summary, fields template.HTML
}

type authorKey struct {
	name, art string
	mod       bool
}

func (b *commentWriter) author(it *item) {
	k := authorKey{it.Author, it.Avatar, it.Mod}
	if html, ok := b.authors[k]; ok {
		b.put(html)
		return
	}
	start := b.Len()
	if it.Anonymous() {
		b.put(`<span class="author">`)
	} else {
		b.put(`<a class="author" href="/u/`, escaped(url.PathEscape(it.Author)), `">`)
	}
	writeAvatar(&b.Buffer, it.Author, it.Avatar)
	b.put(` <span>`, escaped(it.Byline()), `</span>`)
	if it.Anonymous() {
		b.put(`</span>`)
	} else {
		if it.Mod {
			b.put(`<span class="mod-badge" title="Moderator in this community">MOD</span>`)
		}
		b.put(`</a>`)
	}
	// Do not retain extra SVGs for an unbounded number of distinct authors.
	if b.authors != nil && len(b.authors) < threadBatch {
		b.authors[k] = template.HTML(b.Bytes()[start:])
	}
}

func (it *item) AuthorHTML() template.HTML {
	var b commentWriter
	b.author(it)
	return b.html()
}

func (b *commentWriter) heading(r row) error {
	it := r.Item
	live := it.Status == "live"
	b.put(`<div class="comment-heading"><div class="meta">`)
	if live {
		b.author(it)
		if r.Story != nil && it.Author == r.Story.Author {
			b.put(`<span class="tag">OP</span>`)
		}
	} else if err := r.pages.ExecuteTemplate(b, "placeholder-author", it); err != nil {
		return err
	}
	if it.ParentAuthor != "" {
		b.put(`<a class="parent-link" href="`, escaped(r.CommentLink(it.Parent)), `" aria-label="In reply to `,
			escaped(it.ParentAuthor), `" title="Go to the parent comment by `, escaped(it.ParentAuthor))
		b.put(`"><svg class="icon" aria-hidden="true" viewBox="0 0 64 64" fill="currentColor">
                <path d="M38 11h6a15 15 0 0 1 0 30H20v13L4 38l16-16v13h24a9 9 0 0 0 0-18h-6z"/>
              </svg> `)
		b.put(escaped(it.ParentAuthor), `</a>`)
	}
	if r.ownsItem() {
		b.put(`<span class="own-label">Your comment</span>`)
	}
	if it.Unread && r.Path == "/replies" {
		b.put(`<span class="unread-label">NEW</span>`)
	}
	b.put(`<span class="comment-links"><a class="comment-time" href="`, escaped(r.DiscussionLink(it)), `" title="`)
	if live {
		b.put(escaped(dateTime(it.Time)))
	} else {
		b.put("Original posting time")
	}
	b.put(`">`, escaped(age(r.Now, it.Time)), `</a>`)
	if r.View == "feed" {
		b.put(`<a title="View this comment in the full thread" href="`, escaped(it.Link()), `">context</a>`)
	} else if it.Parent != it.Root && it.ParentAuthor == "" {
		b.put(`<a href="`, escaped(r.CommentLink(it.Parent)), `">parent</a>`)
	}
	if it.Next != 0 {
		b.put(`<a href="#c`, decimal(it.Next), `" aria-label="Next branch">next<span class="branch-label"> branch</span> ↓</a>`)
	}
	if live {
		b.authorActions(r)
	}
	if (live || it.HiddenComment()) && r.User.CanModerate(it.Sub) {
		b.put(`<a class="mod-link" href="/review?id=`, decimal(it.ID), `">Moderate</a>`)
	}
	b.put(`</span></div>`)
	if r.Story != nil {
		// The name stays the same in both states. The script adds the
		// number of comments while the branch is closed.
		b.put(`<button type="button" class="fold link" hidden aria-expanded="true" aria-label="Branch`)
		if live {
			b.put(` by `, escaped(it.Byline()))
		}
		b.put(`">[−]</button>`)
	}
	b.put(`</div>`)
	return nil
}

// The editor's controls depend on this reader's balance and daily limit.
// Reuse them only within this document. Root and parent are per reply.
func (b *commentWriter) reply(r row) error {
	if b.summary == "" {
		var out strings.Builder
		if err := r.pages.ExecuteTemplate(&out, "reply-summary", r); err != nil {
			return err
		}
		b.summary = template.HTML(out.String())
		if r.User != nil {
			out.Reset()
			if err := r.pages.ExecuteTemplate(&out, "composer-fields", r); err != nil {
				return err
			}
			b.fields = template.HTML(out.String())
		}
	}
	b.put(`<details class="composer">`, b.summary)
	if r.User != nil {
		b.put(`<form method="post" action="/comment" class="stack composer" data-composer>
  <input type="hidden" name="csrf" value="`)
		b.put(escaped(r.CSRF), `"><input type="hidden" name="root" value="`, decimal(r.Item.Root),
			`"><input type="hidden" name="parent" value="`, decimal(r.Item.ID), `">`, b.fields, `</form>`)
	} else {
		b.put(`<div class="inline"><a href="/login?next=`, escaped(url.QueryEscape(r.Item.Link())), `">Log in to reply</a></div>`)
	}
	b.put(`</details>`)
	return nil
}

// Stop at the first rune that will not fit, even on a long parent.
func commentExcerpt(text string) string {
	n := 0
	for i := range text {
		if n == 110 {
			return text[:i] + "…"
		}
		n++
	}
	return text
}

// Newest gives each reply its parent's byline and a short excerpt. In
// feeds the source is the story. Never excerpt a hidden parent's text.
func (b *commentWriter) source(r row) error {
	src := r.Item.Source
	switch {
	case src.Status == "discussion":
		b.put(`<a class="source" href="`, escaped(src.Link()), `">`, escaped(src.Title))
	case src.Status != "live":
		b.put(`<a class="source" href="`, escaped(r.DiscussionLink(src)), `">↳ `)
		if err := r.pages.ExecuteTemplate(b, "placeholder-label", src); err != nil {
			return err
		}
	case r.Story != nil:
		text := src.Title
		if text == "" {
			text = commentExcerpt(src.Text)
		}
		b.put(`<a class="source" href="`, escaped(r.DiscussionLink(src)), `">↳ `, escaped(src.Byline()), ` · `, escaped(text))
	default:
		b.put(`<a class="source" href="`, escaped(src.Permalink()), `">`, escaped(src.Title))
	}
	b.put(`</a>`)
	return nil
}

func (b *commentWriter) comment(r row) error {
	it := r.Item
	live := it.Status == "live"
	b.put(`<article class="comment" id="c`, decimal(it.ID), `"`)
	if r.ownsItem() {
		b.put(` data-own`)
	} else if live {
		b.put(` data-seq="`, decimal(it.Seq), `"`)
	}
	b.put(`>`)
	if it.Source != nil {
		if err := b.source(r); err != nil {
			return err
		}
	}
	b.put(`<div class="comment-row">`)
	b.score(r)
	b.put(`<div class="comment-content">`)
	if err := b.heading(r); err != nil {
		return err
	}
	if live {
		b.put(`<div class="body"`)
		if it.Unread {
			b.put(` data-unread="`, decimal(it.ID), `"`)
		}
		b.put(`>`)
		writeBody(&b.Buffer, it.Text)
		b.put(`</div>`)
		if r.Path == "/review" {
			if err := r.pages.ExecuteTemplate(b, "review-actions", r); err != nil {
				return err
			}
		}
	} else if err := r.pages.ExecuteTemplate(b, "placeholder-body", it); err != nil {
		return err
	}
	b.put(`</div>`)
	if live {
		b.put(`<div class="comment-controls">`)
		b.reactions(r)
		if r.CanReply() {
			if err := b.reply(r); err != nil {
				return err
			}
		}
		b.saveShare(r)
		b.put(`</div>`)
	}
	b.put(`</div>`)
	return nil
}

func (b *commentWriter) branch(out io.Writer, r row) error {
	if err := b.comment(r); err != nil {
		return err
	}
	if children := r.Item.Children; len(children) > 0 {
		b.put(`<div class="branch">`)
		if _, err := b.WriteTo(out); err != nil {
			return err
		}
		for _, it := range children {
			if err := b.branch(out, row{r.page, it}); err != nil {
				return err
			}
		}
		if r.Item.DirectReplies > len(children) {
			b.put(`<a class="more-replies" href="`, escaped(r.Item.Link()), `">View all `, decimal(int64(r.Item.DirectReplies)),
				` replies in context →</a>`)
		}
		b.put(`</div>`)
	}
	b.put(`</article>`)
	_, err := b.WriteTo(out)
	return err
}

func (r row) CommentHTML() (template.HTML, error) {
	var b commentWriter
	var out strings.Builder
	if err := b.branch(&out, r); err != nil {
		return "", err
	}
	return template.HTML(out.String()), nil
}

// The layout ends at the comment list. Keep the same bounded streaming
// writer for the layout, the generated rows and the footer.
func (p *page) writeHTML(out io.Writer) error {
	if err := p.pages.ExecuteTemplate(out, "layout", p); err != nil {
		return err
	}
	if p.View == "thread" {
		b := commentWriter{authors: make(map[authorKey]template.HTML)}
		for _, it := range p.Items {
			if err := b.branch(out, row{p, it}); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(out, "</section>\n"); err != nil {
			return err
		}
	}
	return p.pages.ExecuteTemplate(out, "footer", p)
}
