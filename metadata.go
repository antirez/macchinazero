package main

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const tagline = "News and discussion from Italy’s hacker community."

type metadata struct {
	Title, Description, URL, Image, Alt, Type string
	Schema                                    map[string]any
}

func excerpt(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) > 160 {
		return strings.TrimSpace(string(r[:159])) + "…"
	}
	return text
}

// Only strip tags from the trusted formatter output, where all user text
// is already escaped. Return ordinary text for contextual template escaping.
var formattingTags = regexp.MustCompile(`<[^>]*>`)
var blockSpacing = strings.NewReplacer(
	"<q>", "\n", "</q>", "\n", "<pre>", "\n", "</pre>", "\n",
	"<ul>", "\n", "<ol>", "\n", "</li>", "\n", "<hr>", "\n",
	"<h2>", "\n", "</h2>", "\n", "<h3>", "\n", "</h3>", "\n",
)

func storyPlain(raw string) string {
	if !strings.ContainsAny(raw, "[]*_-+#.\\`>") {
		return raw
	}
	rendered := blockSpacing.Replace(string(storyBody(raw)))
	return strings.TrimSpace(html.UnescapeString(formattingTags.ReplaceAllString(rendered, "")))
}

func storyDescription(it *item, plain string) string {
	if text := excerpt(plain); text != "" {
		return text
	}
	where := "Macchina Zero"
	if it.Sub != "" {
		where += " " + communityLabel(it.Sub)
	}
	if host := domain(it.URL); host != "" {
		return "Discuss this link from " + host + " on " + where + "."
	}
	return "Join the discussion on " + where + "."
}

// Allow only public views. A form, error, private feed or deleted story
// never inherits metadata from its return path, target or signed-in reader.
func (p *page) Metadata() *metadata {
	if p.Offer != nil {
		return nil
	}
	// Keep the first page of an empty community or profile discoverable.
	// Older pages can become empty as stories disappear or decisions expire.
	if p.Prev != "" && len(p.Items) == 0 && len(p.Decisions) == 0 {
		return nil
	}
	m := &metadata{Title: p.Title + " · Macchina Zero", Type: "website", Image: p.origin + "/static/social.png", Alt: "Macchina Zero above the Rome skyline at sunset"}
	switch p.View {
	case "thread":
		it := p.Story
		if it == nil || it.Status != "live" {
			return nil
		}
		m.Type = "article"
		plain := storyPlain(it.Text)
		m.Description = storyDescription(it, plain)
		if !it.Anonymous() && plain != "" {
			m.Schema = map[string]any{"@context": "https://schema.org", "@type": "DiscussionForumPosting", "url": p.origin + p.Path,
				"headline": it.Title, "text": plain, "commentCount": it.Count, "datePublished": time.Unix(it.Time, 0).UTC().Format(time.RFC3339),
				"author": map[string]string{"@type": "Person", "name": it.Author, "url": p.origin + "/u/" + it.Author}}
		}
		if supportedText(it.Title) {
			m.Image = p.origin + "/card" + it.Link() + ".png"
			m.Alt = it.Title
		}
	case "feed":
		switch {
		case p.Profile != nil:
			m.Type = "profile"
			m.Description = excerpt(p.Profile.Bio)
			if m.Description == "" {
				m.Description = "Stories and comments by " + p.Profile.Name + " on Macchina Zero."
			}
			m.Image = p.origin + "/card/u/" + p.Profile.Name + ".png"
			m.Alt = p.Profile.Name + " on Macchina Zero"
		case p.Sub != "" && p.Opened != 0:
			m.Description = p.Description
			if m.Description == "" {
				m.Description = "News and discussion in " + communityLabel(p.Sub) + " on Macchina Zero."
			}
			m.Image = p.origin + "/card/s/" + p.Sub + ".png"
			m.Alt = communityLabel(p.Sub) + " on Macchina Zero"
		case p.Path == "/parade":
			m.Description = "Pixel avatars and their discussions on Macchina Zero."
		case p.Path == "/":
			m.Title = "Macchina Zero"
			m.Description = tagline
		case p.Path == "/new":
			m.Description = "The latest stories submitted to Macchina Zero."
		case p.Path == "/comments":
			m.Description = "Recent comments across discussions on Macchina Zero."
		default:
			return nil
		}
	case "communities":
		if p.Query != "" {
			return nil
		}
		m.Description = "Explore the communities on Macchina Zero."
	case "about":
		m.Description = "A guide to stories, communities and streetcred on Macchina Zero."
	case "privacy":
		m.Description = "How Macchina Zero handles personal data and privacy requests."
	case "modlog":
		m.Description = "Public moderation decisions on Macchina Zero."
	default:
		return nil
	}
	m.URL = p.publicURL()
	if m.URL == p.origin+"/" {
		m.Schema = map[string]any{"@context": "https://schema.org", "@type": "WebSite", "name": "Macchina Zero", "url": m.URL, "description": m.Description}
	}
	return m
}

// Keep different feeds and pages distinct. All comment anchors, focus
// links and alternative thread orderings refer to the full discussion.
func (p *page) publicURL() string {
	base := p.origin + p.Path
	if p.View != "feed" && p.View != "modlog" {
		return base
	}
	args := url.Values{}
	if (p.Sub != "" || p.Profile != nil) && p.Mode != "" {
		args.Set("show", p.Mode)
	}
	if p.View == "modlog" && p.Sub != "" {
		args.Set("sub", p.Sub)
	}
	if n := number(p.r.URL.Query().Get("page")); n > 1 {
		args.Set("page", num(n))
	}
	if len(args) > 0 {
		return base + "?" + args.Encode()
	}
	return base
}
