package main

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

var (
	profileChange = script("profile", "authority")
	profileCounts = script("profile_counts", "front")
	profileFeed   = script("profile_feed")
)

// The published total includes both stories and comments, including replies.
func (u *account) Comments() int64 { return u.Accepted - u.Stories }

// Filter inside Redis, where the kind of each entry is known. Filtering
// a loaded page instead would leave gaps in it.
func (p *page) profileIDs(start int64) ([]int64, error) {
	c := p.primary.Get()
	defer c.Close()
	return redis.Int64s(profileFeed.Do(c, p.prefix, p.Profile.Name, p.Mode, start, feedSize+1))
}

// Keep the visible host unambiguous. Use ASCII DNS names (including
// punycode) or canonical IP literals. Never resolve or fetch the address.
func profileURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	invalid := bad("Use a full HTTPS address with a valid domain and no credentials.")
	if _, err := linkKey(raw); err != nil || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return "", invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return "", invalid
		}
	}
	if ip := net.ParseIP(host); ip == nil {
		if len(host) > 253 || !strings.Contains(host, ".") || strings.HasPrefix(u.Host, "[") {
			return "", invalid
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return "", invalid
			}
			for _, c := range label {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
					return "", invalid
				}
			}
		}
		// Browsers can interpret numeric suffixes as non-canonical IPv4.
		last := host[strings.LastIndexByte(host, '.')+1:]
		if last[0] < 'a' || last[0] > 'z' {
			return "", invalid
		}
	} else if strings.HasPrefix(u.Host, "[") != strings.Contains(host, ":") {
		return "", invalid
	}
	u.Host = strings.ToLower(u.Host)
	if len(u.String()) > 2048 {
		return "", invalid
	}
	return u.String(), nil
}

func (u *account) WebsiteLabel() string {
	link, err := url.Parse(u.Website)
	if err != nil {
		return ""
	}
	path := link.EscapedPath()
	if utf8.RuneCountInString(path) > 35 {
		path = string([]rune(path)[:34]) + "…"
	}
	return link.Host + path
}

func (q *request) changeProfile(f url.Values) error {
	actor, target, action := q.viewer(), q.viewer(), f.Get("action")
	var bio, link string
	switch action {
	case "save":
		bio = strings.Join(strings.Fields(f.Get("bio")), " ")
		if bio != "" && (!validText(bio, 160) || strings.IndexFunc(bio, unicode.IsControl) >= 0) {
			return bad("Use a single line of up to 160 characters.")
		}
		var err error
		link, err = profileURL(strings.TrimSpace(f.Get("website")))
		if err != nil {
			return err
		}
	case "lock", "unlock":
		target = f.Get("name")
		if !q.User.Mod || target == actor || !username.MatchString(target) {
			return missing()
		}
	default:
		return bad("Unknown profile action.")
	}
	if _, err := q.run(profileChange, action, actor, target, bio, link, f.Get("version")); err != nil {
		return err
	}
	if action == "save" {
		return q.redirect("/account?saved=profile#public-profile")
	}
	return q.redirect("/u/" + target)
}
