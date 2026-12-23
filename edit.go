package main

import (
	"net/http"
	"net/url"
	"strings"
)

const editWindow = 24 * 60 * 60
const deleteWindow = 7 * editWindow

func anonymousAuthor() string { return "ghost-" + digest(token())[:16] }

func (r row) CanAnonymize() bool {
	return r.ownsItem() && r.Now-r.Item.Time >= deleteWindow
}

// These predicates control the links and forms. Redis repeats the checks
// at commit time, including the case where a first reply just arrived.
func (r row) ownsItem() bool {
	return r.User != nil && r.Item.Status == "live" && r.Item.Author == r.User.Name
}

func (r row) CanEdit() bool {
	return r.ownsItem() && r.Now-r.Item.Time < editWindow
}

func (r row) CanDelete() bool {
	if !r.ownsItem() {
		return false
	}
	if r.Item.Story() {
		return !r.Item.HasComments && r.Now-r.Item.Time < deleteWindow
	}
	return r.Now-r.Item.Time < deleteWindow || !r.Item.archive && !r.User.CoversEarlier()
}

func (p *page) authorForm(path, rawID string) error {
	id, err := parseID(rawID)
	if err != nil {
		return err
	}
	p.Target, err = p.get(id, "")
	if err != nil {
		return err
	}
	r := row{p, p.Target}
	if !r.ownsItem() {
		return missing()
	}
	if path == "/edit" {
		if !r.CanEdit() {
			return bad("You can edit for 24 hours after posting.")
		}
		p.View, p.Title = "edit-comment", p.lang.text("title.edit_comment")
		if p.Target.Story() {
			p.View, p.Title = "edit", p.lang.text("title.edit_story")
			return p.loadPins(p.Target, false)
		}
	} else if path == "/anonymize" {
		if !r.CanAnonymize() {
			return bad("You can remove your name after seven days.")
		}
		p.View, p.Title = "anonymize", p.lang.text("title.remove_name")
	} else {
		if !r.CanDelete() {
			if r.CanAnonymize() {
				return bad("After seven days you can remove your name. For privacy requests, contact the operator through Privacy.")
			}
			return bad("You can delete a story within seven days and only before its first comment.")
		}
		p.View, p.Title = "delete", p.lang.text("title.delete_comment")
		if p.Target.Story() {
			p.Title = p.lang.text("title.delete_story")
		}
	}
	return nil
}

func (q *request) afterEdit(it *item) error {
	if it.Story() {
		return q.publicationResult(it.Permalink(), http.StatusNoContent)
	}
	return q.publicationResult("/edit?id="+num(it.ID)+"&saved="+num(it.Version), http.StatusNoContent)
}

// Keep the URL, community, author and publication time from the original.
// Older story forms post only the title. Missing text must preserve the
// existing body, while an explicit empty value can clear it on a link.
func (q *request) changeItem(path string, f url.Values) error {
	id, err := parseID(f.Get("id"))
	if err != nil {
		return err
	}
	it, err := q.get(id, "")
	if err != nil {
		return err
	}
	if it.Status != "live" || it.Author != q.viewer() {
		return missing()
	}
	// A separate URL keeps live previews read-only even if the request
	// loses a field. Older forms posted an explicit Preview action to /edit.
	if path == "/edit/preview" || path == "/edit" && f.Get("action") == "preview" {
		if it.Story() || f.Get("version") != num(it.Version) || q.Now-it.Time >= editWindow {
			return bad("This draft is out of date. Reload the comment before editing.")
		}
		text, err := commentText(f)
		if err != nil {
			return err
		}
		if path == "/edit/preview" {
			q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
			return q.templates().ExecuteTemplate(q.w, "comment-preview", text)
		}
		return q.render(200, &page{request: q, Target: it, View: "edit-comment",
			Title: q.lang.text("notice.edit_comment"), Draft: text, Message: q.lang.text("notice.unsaved_changes")})
	}
	args := []any{path[1:], q.Now, q.viewer(), id, strings.Join(terms(it.Title), " "), f.Get("version")}
	var added []string
	if path == "/edit" {
		original := it.Text
		unchanged := false
		var changedBody []any
		if it.Story() {
			title, err := storyTitle(f)
			if err != nil {
				return err
			}
			args = append(args, title, strings.Join(terms(title), " "))
			unchanged = title == it.Title

			if f.Has("text") {
				text, err := storyText(f.Get("text"), it.URL)
				if err != nil {
					return err
				}
				if text != it.Text {
					draft := content{Title: title, URL: it.URL, Text: text}
					if handled, err := q.confirmStoryPrice(f, it, draft); handled {
						return err
					}
					it.Text = text
					opening, article, price := splitStory(text)
					changedBody = []any{opening, price, article}
					unchanged = false
				}
			}
			it.Title = title // Use the accepted title for the redirect.
		} else {
			text, err := commentText(f)
			if err != nil {
				return err
			}
			args = append(args, text, "")
			unchanged = text == it.Text
			it.Text = text
		}
		// Avoid a write and guest cache eviction for unmodified forms.
		if unchanged && f.Get("version") == num(it.Version) && q.Now-it.Time < editWindow {
			return q.afterEdit(it)
		}
		if !it.Story() || changedBody != nil {
			mentions, communityTags, err := mentionCandidates(it.Text, it.Story())
			if err != nil {
				return err
			}
			var removed string
			added, removed = linkChanges(original, it)
			args = append(args, mentions, communityTags, removed)
			args = append(args, changedBody...)
		}
	} else if path == "/anonymize" {
		if f.Get("confirm") != "anonymize" {
			return bad("Confirm that you want to remove your name.")
		}
		args = append(args, anonymousAuthor(), q.detachedID(it.ID, it.Time))
	} else if f.Get("confirm") != "yes" {
		return bad("Confirm deletion first.")
	} else if it.Story() {
		args = append(args, q.deletedStoryID(it.ID, it.Time))
	} else {
		args = append(args, q.deletedCommentID(it.ID, it.Time))
	}
	result, err := q.run(moderate, args...)
	if err != nil {
		return err
	}
	if path == "/edit" {
		if result == "edited" {
			it.Version++
			q.queueLinks(it, added)
		}
		return q.afterEdit(it)
	}
	if path == "/anonymize" {
		return q.redirect(it.Permalink())
	}
	if err := q.purgeBody(id); err != nil {
		return err
	}
	if it.Story() {
		return q.redirect("/")
	}
	return q.redirect(it.Link())
}
