package main

import (
	"net/url"
	"strings"
)

const editWindow = 24 * 60 * 60

// These predicates control the links and forms. Redis repeats the checks
// at commit time, including the case where a first reply just arrived.
func (r row) ownsItem() bool {
	return r.User != nil && r.Item.Status == "live" && r.Item.Author == r.User.Name
}

func (r row) CanEdit() bool {
	return r.ownsItem() && r.Now-r.Item.Time < editWindow
}

func (r row) CanDelete() bool {
	if !r.Item.Story() {
		return r.ownsItem()
	}
	return r.CanEdit() && !r.Item.HasComments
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
		p.View, p.Title = "edit-comment", "Edit comment"
		if p.Target.Story() {
			p.View, p.Title = "edit", "Edit story"
			return p.loadPins(p.Target, false)
		}
	} else {
		if !r.CanDelete() {
			return bad("You can delete a story within 24 hours and only before its first comment.")
		}
		p.View, p.Title = "delete", "Delete comment"
		if p.Target.Story() {
			p.Title = "Delete story"
		}
	}
	return nil
}

func (q *request) afterEdit(it *item) error {
	if it.Story() {
		return q.redirect(it.Link())
	}
	return q.redirect("/edit?id=" + num(it.ID) + "&saved=" + num(it.Version))
}

// Keep the community, author and publication time from the original.
// Older story forms post only the title, or the title and text. A missing
// field must preserve the existing link or body, while an explicit empty
// value clears it. A story still needs one of the two.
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
	args := []any{path[1:], q.Now, q.viewer(), id, strings.Join(terms(it.Title), " "), f.Get("version")}
	if path == "/edit" {
		// An older open tab can still submit Preview. Keep its draft in
		// the textarea without treating that submission as a save.
		if f.Get("action") == "preview" {
			if it.Story() || f.Get("version") != num(it.Version) || q.Now-it.Time >= editWindow {
				return bad("This draft is out of date. Reload the comment before editing.")
			}
			text, err := commentText(f)
			if err != nil {
				return err
			}
			return q.render(200, &page{request: q, Target: it, View: "edit-comment",
				Title: "Edit comment", Draft: text, Message: "Unsaved changes"})
		}
		unchanged := false
		if it.Story() {
			title, err := storyTitle(f)
			if err != nil {
				return err
			}
			args = append(args, title, strings.Join(terms(title), " "))
			unchanged = title == it.Title
			link, text := it.URL, it.Text
			if f.Has("url") {
				link = strings.TrimSpace(f.Get("url"))
			}
			if f.Has("text") {
				text = f.Get("text")
			}
			if f.Has("text") || link != it.URL {
				if text, err = storyText(text, link); err != nil {
					return err
				}
			}
			// Name only the fields that changed. Redis compares the new
			// link with those published in the past seven days.
			if link != it.URL {
				duplicate := ""
				if link != "" {
					if duplicate, err = linkKey(link); err != nil {
						return err
					}
				}
				args = append(args, "url", link, "duplicate", duplicate)
				unchanged = false
			}
			if text != it.Text {
				args = append(args, "text", text)
				unchanged = false
			}
		} else {
			text, err := commentText(f)
			if err != nil {
				return err
			}
			args = append(args, text)
			unchanged = text == it.Text
		}
		// Avoid a write and guest cache eviction for unmodified forms.
		if unchanged && f.Get("version") == num(it.Version) && q.Now-it.Time < editWindow {
			return q.afterEdit(it)
		}
	} else if f.Get("confirm") != "yes" {
		return bad("Confirm deletion first.")
	}
	result, err := q.run(moderate, args...)
	if err != nil {
		return err
	}
	if path == "/edit" {
		if result == "edited" {
			it.Version++
		}
		return q.afterEdit(it)
	}
	if err := q.purgeBody(id); err != nil {
		return err
	}
	if it.Story() {
		return q.redirect("/")
	}
	return q.redirect(it.Link())
}
