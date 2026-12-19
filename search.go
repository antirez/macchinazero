package main

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/gomodule/redigo/redis"
)

func searchKey(query string) (string, error) {
	if tag, value, ok := strings.Cut(query, ":"); ok {
		switch strings.ToLower(tag) {
		case "site":
			name := searchDomain(value)
			if name == "" {
				return "", bad("Enter a domain such as site:example.com without a protocol or path.")
			}
			return "domain:" + name, nil
		case "author":
			name := strings.ToLower(value)
			if !username.MatchString(name) {
				return "", bad("Enter a username such as author:marta.")
			}
			return "by-stories:" + name, nil
		}
	}
	words := terms(query)
	if len(words) == 0 {
		return "", bad("Search for a word of at least two characters.")
	}
	return "word:" + words[0], nil
}

// Match the submitted hostname exactly, treating www as an alias. Paths,
// query parameters and other subdomains never contribute search keys.
func searchDomain(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 || !strings.Contains(host, ".") {
		return ""
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		for _, r := range label {
			if r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
				return ""
			}
		}
	}
	return strings.TrimPrefix(host, "www.")
}

func storyDomain(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return searchDomain(u.Hostname())
}

var domainUpgrade = script("domain_upgrade", "front")

// URLs live on body shards. Read one batch in Go and let the primary commit
// the index entries and cursor together before returning the next IDs.
func (s *store) upgradeDomains() error {
	c := s.primary.Get()
	defer c.Close()
	args := []any{s.prefix}
	for {
		batch, err := redis.Int64s(domainUpgrade.Do(c, args...))
		if err != nil || len(batch) == 0 {
			return err
		}
		stories, err := s.items(batch[2:], "")
		if err != nil {
			return err
		}
		args = append(args[:1], batch[0], batch[1])
		for _, story := range stories {
			if name := storyDomain(story.URL); name != "" {
				args = append(args, story.ID, name)
			}
		}
	}
}
