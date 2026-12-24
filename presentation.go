package main

import (
	_ "embed"
	"html/template"
	"net/url"
	"strings"
	"time"
)

// Render these same fixed bytes before the stylesheet and hash them for
// the CSP. No request data enters the script, including on cached pages.
//
//go:embed web/theme.js
var themeInit string

// Run inside the notice as it is parsed, before deferred scripts load.
//
//go:embed web/just-posted.js
var justPostedInit string

// Restore the disclosure before first paint, only on personalized Home.
//
//go:embed web/home-communities.js
var homeFoldInit string

var helpers = template.FuncMap{
	"webRelease":        func() string { return webRelease },
	"dailyEarningLimit": func() int { return dailyEarningLimit },
	"chatPassCost":      func() int { return chatPassCost },
	"chatIncludedChars": func() int { return chatIncludedChars },
	"themeInit":         func() template.JS { return template.JS(themeInit) },
	"justPostedInit":    func() template.JS { return template.JS(justPostedInit) },
	"homeFoldInit":      func() template.JS { return template.JS(homeFoldInit) },
	"age":               age,
	"day":               func(t int64) string { return time.Unix(t, 0).UTC().Format("2 Jan 2006") },
	"date":              dateTime,
	"avatar":            avatar,
	"defaultAvatar":     defaultAvatar,
	"c64":               func() string { return c64 },
	"zx":                func() string { return zx },
	"icon":              icon,
	"scope":             communityLabel,
	"cardReason":        cardReason,
	"cardLength":        cardLength,
	"wordmark":          communityWordmark,
	"body":              body,
	"storyBody":         storyBody,
	"codeLanguages":     func() []*codeLanguage { return codeLanguages },
	"domain":            domain,
	"preview":           commentExcerpt,
	"row":               func(p *page, it *item) row { return row{p, it} },
	"plus":              func(a, b int) int { return a + b },
}

type row struct {
	*page
	Item *item
}

// Labels follow the community wordmark. Links still use /s/name.
func communityLabel(sub string) string {
	if sub == "" {
		return "Home"
	}
	return "/" + sub
}

// A discussion or an edit page inherits its community from the item.
func (p *page) CurrentSub() string {
	if p.Story != nil {
		return p.Story.Sub
	}
	if p.Target != nil {
		return p.Target.Sub
	}
	return p.Sub
}

func (p *page) ScopedURL(path string) string {
	sub := p.CurrentSub()
	if sub == "" {
		return path
	}
	return path + "?sub=" + url.QueryEscape(sub)
}

func dateTime(t int64) string {
	return time.Unix(t, 0).UTC().Format("2 Jan 2006, 15:04 UTC")
}

func age(now, t int64) string {
	seconds := now - t
	if seconds < 60 {
		return "just now"
	}
	if seconds < 3600 {
		return num(seconds/60) + "m ago"
	}
	if seconds < 86400 {
		return num(seconds/3600) + "h ago"
	}
	if seconds < 604800 {
		return num(seconds/86400) + "d ago"
	}
	return time.Unix(t, 0).UTC().Format("2 Jan 2006")
}

const smile = "M5 5h2v2H5zM9 5h2v2H9zM4 9h2v1h4V9h2v1h-1v1h-1v1H6v-1H5v-1H4z"

var icons = map[string]string{
	"system":   "M1 1h14v1h1v9h-1v1H9v1h3v2H4v-2h3v-1H1v-1H0V2h1zM2 3v7h12V3zM8 4h5v5H8z",
	"sun":      "M7 0h2v3H7zM7 13h2v3H7zM0 7h3v2H0zM13 7h3v2h-3zM2 2h2v2H2zM12 2h2v2h-2zM2 12h2v2H2zM12 12h2v2h-2zM6 4h4v1h1v1h1v4h-1v1h-1v1H6v-1H5v-1H4V6h1V5h1z",
	"moon":     "M6 1h3v1H8v1H7v5h1v1h1v1h5V9h1v2h-1v1h-1v1h-1v1h-2v1H5v-1H3v-2H2v-2H1V6h1V4h1V3h1V2h2zM12 1h1v2h2v1h-2v2h-1V4h-2V3h2z",
	"external": "M1 3h6v2H3v8h8V9h2v6H1zM9 1h6v6h-2V5h-1v1h-1v1h-1v1H9v1H8v1H6V8h1V7h1V6h1V5h1V4h1V3H9z",
	"tab":      "M1 2h14v12H1zM3 4v1h1V4zM5 4v1h1V4zM3 7v5h10V7z",
	"new-tab":  "M1 1h11v2H3v8H1zM5 5h10v10H5zM7 9v4h6V9z",
	"pin":      "M4 1h8v2h-1v4h2v2h1v2H9v4H7v-4H2V9h1V7h2V3H4z",
	"up":       "M7 2h2v2h2v2h2v2h2v2H1V8h2V6h2V4h2zM5 10h6v4H5z",
	"down":     "M5 2h6v4h4v2h-2v2h-2v2H9v2H7v-2H5v-2H3V8H1V6h4z",
	"bubble":   "M1 2h14v10H8v1H6v1H4v1H3v-3H1zM3 4v6h2v2h1v-1h1v-1h6V4z",
	"save":     "M3 1h10v14h-2v-2H9v-1H7v1H5v2H3zM5 3v8h1v-1h4v1h1V3z",
	"saved":    "M3 1h10v14h-2v-2H9v-1H7v1H5v2H3z",
	"share":    "M8 1h1v1h1v1h1v1h1v1h1v1h1v1h1v2h-1v1h-1v1h-1v1h-1v1h-1v1H9v1H8v-5H5v1H4v1H3v1H2v2H1v-5h1V8h1V7h1V6h2V5h2z",
	"link":     "M2 4h5v2H2v4h5v2H2v-1H1v-1H0V6h1V5h1zM9 4h5v1h1v1h1v4h-1v1h-1v1H9v-2h5V6H9zM4 7h8v2H4z",
	"more":     "M1 7h3v3H1zM6 7h3v3H6zM11 7h3v3h-3z",
	"plus":     "M7 2h2v5h5v2H9v5H7V9H2V7h5z",
	"search":   "M3 1h7v2h2v7h-1v1h2v2h2v2h-3v-2h-2v-2H3V9H1V3h2zM4 3v1H3v4h1v1h5V8h1V4H9V3z",
	"react":    "M5 1h6v1h2v1h1v2h1v6h-1v2h-1v1h-2v1H5v-1H3v-1H2v-2H1V5h1V3h1V2h2zM5 2v1H3v2H2v6h1v2h2v1h6v-1h2v-2h1V5h-1V3h-2V2z" + smile,
	"react+":   "M5 1h5v1H5v1H3v2H2v6h1v2h2v1h6v-1h2v-2h1V6h1v5h-1v2h-1v1h-2v1H5v-1H3v-1H2v-2H1V5h1V3h1V2h2zM13 0h1v2h2v1h-2v2h-1V3h-2V2h2z" + smile,
	"mail":     "M1 2h14v12H1zM3 4v2h2v2h2v2h2V8h2V6h2V4zM3 8v4h10V8h-1v2h-2v1H6v-1H4V8z",
	"user":     "M6 1h4v1h1v5h-1v1H6V7H5V2h1zM4 9h8v1h2v5H2v-5h2z",
}

var iconHTML = func() map[string]template.HTML {
	m := make(map[string]template.HTML)
	for name := range icons {
		m[name] = makeIcon(name)
	}
	return m
}()

func icon(name string) template.HTML { return iconHTML[name] }
func makeIcon(name string) template.HTML {
	return template.HTML(`<svg class="icon" aria-hidden="true" viewBox="0 0 16 16" fill="currentColor" fill-rule="evenodd"><path d="` + icons[name] + `"/></svg>`)
}

// Buttons and read-only counts use the same names and accessible labels.
type reaction struct {
	Name, Label string
	Count       int
}

func (it *item) Reactions() [6]reaction {
	return [6]reaction{
		{"love", "Love", it.Love},
		{"fun", "Fun", it.Fun},
		{"insightful", "Insightful", it.Insightful},
		{"thanks", "Thank you", it.Thanks},
		{"wtf", "WTF", it.WTF},
		{"sad", "Sad", it.Sad},
	}
}

func (it *item) ReactionCount() int {
	return it.Love + it.Fun + it.Insightful + it.Thanks + it.WTF + it.Sad
}

func (it *item) SelectedReaction() reaction {
	for _, option := range it.Reactions() {
		if option.Name == it.Reaction {
			return option
		}
	}
	return reaction{}
}

func (r row) VotingClosed() bool {
	return r.Now-r.Item.Time >= 14*86400
}

func (r row) CanReact() bool {
	return !r.Item.Story() && r.User != nil && r.User.Name != r.Item.Author && !r.VotingClosed()
}

func (r row) CanReply() bool {
	return !r.Closed && !r.ClosedThreads[r.Item.Root] && (r.Item.Source == nil || r.Item.Source.Status != "discussion")
}

func (p *page) NewTabFor(raw string) bool {
	if raw == "" || p.User == nil || !p.User.NewTab {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	// The www alias and community subdomains lead back to this site.
	site := url.URL{Host: p.host}
	local := strings.ToLower(strings.TrimSuffix(site.Hostname(), "."))
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host != local && !strings.HasSuffix(host, "."+local)
}

func domain(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}
