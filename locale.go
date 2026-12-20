package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
	"sync"
	"time"

	"github.com/gomodule/redigo/redis"
)

type locale string

const (
	english locale = "en"
	italian locale = "it"
)

func (l locale) valid() bool { return l == english || l == italian }

func (l locale) code() string {
	if l == italian {
		return "it"
	}
	return "en"
}

func (s *store) initLanguage(lang locale) error {
	if !lang.valid() {
		return fmt.Errorf("unsupported -lang %q (use en or it)", lang)
	}
	_, err := s.do("SET", s.prefix+"language", string(lang), "NX")
	return err
}

var changeLanguage = script("language", "authority", "modlog")

func (q *request) setLanguage(lang locale) error {
	if !q.User.FounderOf("") {
		return &problem{403, "Only Home founders can change the site language."}
	}
	if !lang.valid() {
		return bad("Unsupported language.")
	}
	if _, err := q.run(changeLanguage, q.viewer(), q.Now, string(lang)); err != nil {
		return err
	}
	return q.redirect("/account?saved=language#site-settings")
}

func (s *store) siteLanguage() (locale, error) {
	v, err := redis.String(s.do("GET", s.prefix+"language"))
	if err == redis.ErrNil {
		return english, nil
	}
	return locale(v), err
}

func loadCatalog(lang locale) map[string]string {
	data, err := files.ReadFile("locales/" + string(lang) + ".json")
	if err != nil {
		panic(err)
	}
	var messages map[string]string
	if err = json.Unmarshal(data, &messages); err != nil {
		panic(err)
	}
	return messages
}

var englishText, italianText = loadCatalog(english), loadCatalog(italian)

func (l locale) text(key string, args ...any) string {
	message := englishText[key]
	if l == italian && italianText[key] != "" {
		message = italianText[key]
	}
	if message == "" {
		panic("missing translation: " + key)
	}
	if len(args) != 0 {
		return fmt.Sprintf(message, args...)
	}
	return message
}

// Validation errors cross the Redis/Lua boundary as English sentences.
// Only look up trusted problem messages, never names, drafts or content.
var italianProblems = func() map[string]string {
	messages := make(map[string]string)
	for key, message := range englishText {
		if !strings.HasPrefix(key, "error.") {
			continue
		}
		translation := italian.text(key)
		switch key {
		case "error.mine_cost", "error.mine_cancelled":
			message = fmt.Sprintf(message, minePrice)
			translation = fmt.Sprintf(translation, minePrice)
		case "error.you_follow":
			message = fmt.Sprintf(message, storySubscriptionLimit)
			translation = fmt.Sprintf(translation, storySubscriptionLimit)
		}
		messages[message] = translation
	}
	return messages
}()

func (l locale) problem(message string) string {
	if l == italian {
		if translation, ok := italianProblems[message]; ok {
			return translation
		}
	}
	return message
}

func (l locale) remaining(pr proposal) string {
	if l != italian {
		return pr.Remaining()
	}
	mins := (pr.Expires() - pr.Now + 59) / 60
	hours := mins / 60
	switch {
	case hours >= 24:
		left := fmt.Sprintf("%d giorni", hours/24)
		if hours/24 == 1 {
			left = "1 giorno"
		}
		if hours%24 != 0 {
			left += fmt.Sprintf(" e %dh", hours%24)
		}
		return "Scade tra " + left
	case hours == 0:
		return fmt.Sprintf("Scade tra %d min", mins)
	case mins%60 == 0:
		return fmt.Sprintf("Scade tra %dh", hours)
	default:
		return fmt.Sprintf("Scade tra %dh %02d min", hours, mins%60)
	}
}

type siteResources struct {
	pages            *template.Template
	worker, manifest []byte
	scripts          map[string][]byte
}

// Templates and helpers are immutable. Never change a shared language while
// a different request is streaming a discussion.
func buildResources(l locale) (*siteResources, error) {
	pages, err := template.New("site").Funcs(helpers).Funcs(template.FuncMap{
		"authorHTML": l.authorHTML, "storyTitle": l.storyTitle,
		"t": l.text, "lang": l.code,
		"age": l.age, "day": l.day, "date": l.dateTime, "remaining": l.remaining,
		"decimalText": func(s string) string {
			if l == italian {
				return strings.ReplaceAll(s, ".", ",")
			}
			return s
		},
		"cacheName": func(s string) string {
			switch s {
			case "Listings":
				return l.text("server.listings")
			case "Discussions":
				return l.text("server.discussions")
			}
			return s
		},
	}).ParseFS(files, "web/*.html")
	if err != nil {
		return nil, err
	}
	worker, err := serviceWorker(pages, l)
	if err != nil {
		return nil, err
	}
	scripts, err := l.scripts()
	if err != nil {
		return nil, err
	}
	manifest, err := l.manifest()
	if err != nil {
		return nil, err
	}
	return &siteResources{pages: pages, worker: worker, scripts: scripts, manifest: manifest}, nil
}

var englishSite = sync.OnceValues(func() (*siteResources, error) { return buildResources(english) })
var italianSite = sync.OnceValues(func() (*siteResources, error) { return buildResources(italian) })

func (a *app) resources(l locale) *siteResources {
	if l == italian {
		return a.it
	}
	return a.en
}

func (q *request) templates() *template.Template { return q.resources(q.lang).pages }

func (l locale) day(t int64) string {
	d := time.Unix(t, 0).UTC()
	if l != italian {
		return d.Format("2 Jan 2006")
	}
	months := [...]string{"", "gen", "feb", "mar", "apr", "mag", "giu", "lug", "ago", "set", "ott", "nov", "dic"}
	return fmt.Sprintf("%d %s %d", d.Day(), months[d.Month()], d.Year())
}

func (l locale) dateTime(t int64) string {
	if l != italian {
		return dateTime(t)
	}
	return l.day(t) + time.Unix(t, 0).UTC().Format(", 15:04 UTC")
}

func (l locale) age(now, t int64) string {
	if l != italian {
		return age(now, t)
	}
	seconds := now - t
	switch {
	case seconds < 60:
		return "adesso"
	case seconds < 3600:
		return num(seconds/60) + " min fa"
	case seconds < 7200:
		return "1 ora fa"
	case seconds < 86400:
		return num(seconds/3600) + " ore fa"
	case seconds < 172800:
		return "1 giorno fa"
	case seconds < 604800:
		return num(seconds/86400) + " giorni fa"
	}
	return l.day(t)
}

func (l locale) storyTitle(it *item) string {
	if it.Status == "discussion" {
		return l.text("title.deleted_story")
	}
	return it.Title
}
