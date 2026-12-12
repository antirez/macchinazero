package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gomodule/redigo/redis"
)

type problem struct {
	code    int
	message string
}

func (p *problem) Error() string { return p.message }
func bad(msg string) error       { return &problem{400, msg} }
func missing() error             { return &problem{404, "Page not found."} }

const maxCachedPage = 4 << 20

type cacheEntry struct {
	body  []byte
	until int64
}
type pageCache struct {
	sync.RWMutex
	pages map[string]cacheEntry
	size  int
}

func (pc *pageCache) lookup(path string, now int64) []byte {
	pc.RLock()
	defer pc.RUnlock()
	if entry := pc.pages[path]; entry.until > now {
		return entry.body
	}
	return nil
}

// Keep large public discussions cacheable without letting a handful of
// responses pin arbitrary buffer capacity. Cached slices are immutable.
func (pc *pageCache) put(path string, now int64, body []byte) {
	const budget = 16 << 20
	if len(body) > maxCachedPage {
		return
	}
	pc.Lock()
	defer pc.Unlock()
	if pc.pages == nil {
		pc.pages = make(map[string]cacheEntry)
	}
	for key, entry := range pc.pages {
		if key == path || entry.until <= now || len(pc.pages) >= 64 || pc.size+len(body) > budget {
			delete(pc.pages, key)
			pc.size -= len(entry.body)
		}
	}
	pc.pages[path] = cacheEntry{bytes.Clone(body), now + 5}
	pc.size += len(body)
}

type request struct {
	*app
	w        http.ResponseWriter
	r        *http.Request
	Now      int64
	User     *account
	CSRF     string
	renew    bool
	Work     *challenge
	cacheKey string
	ip       net.IP
	source   string
}

func (q *request) signupNetwork() string {
	return q.sign("signup-network", num(q.Now/3600), q.networkPrefix())
}

// Count registrations per IPv4 /24 or IPv6 /48, across workers.
func (q *request) networkPrefix() string {
	network := q.ip.To4()
	if network == nil {
		network = q.ip[:6]
	} else {
		network = network[:3]
	}
	return string(network)
}

func (q *request) viewer() string {
	if q.User == nil {
		return ""
	}
	return q.User.Name
}
func (q *request) redirect(path string) error {
	http.Redirect(q.w, q.r, path, http.StatusSeeOther)
	return nil
}

func (a *app) cookieName(name string) string {
	if a.secure {
		return "__Host-mz-" + name
	}
	return "mz-" + name
}
func (q *request) cookie(name string) string {
	cookie, err := q.r.Cookie(q.cookieName(name))
	if err != nil || len(cookie.Value) != 43 {
		return ""
	}
	return cookie.Value
}
func (q *request) setCookie(name, value string, seconds int) {
	http.SetCookie(q.w, &http.Cookie{Name: q.cookieName(name), Value: value, Path: "/", MaxAge: seconds,
		HttpOnly: true, Secure: q.secure, SameSite: http.SameSiteLaxMode})
}

// Only a small set of same-origin destinations can be used after POST.
func localPath(raw string) string {
	u, err := url.ParseRequestURI(raw)
	if err != nil || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") ||
		strings.ContainsAny(u.Path, "\\\r\n") || u.IsAbs() || u.Host != "" {
		return "/"
	}
	return u.RequestURI()
}

func scriptHash(script string) string {
	sum := sha256.Sum256([]byte(script))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

var contentSecurityPolicy = "default-src 'none'; script-src 'self' " + scriptHash(themeInit) +
	"; worker-src 'self'; connect-src 'self'; img-src 'self'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", contentSecurityPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Cache-Control", "private, no-store")
	if a.secure {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	if r.Method != "GET" && r.Method != "POST" && r.Method != "HEAD" {
		h.Set("Allow", "GET, HEAD, POST")
		http.Error(w, "Method not allowed", 405)
		return
	}
	if r.Host != a.host {
		// www is a second spelling of the main site, even when the proxy
		// passes wildcard hosts through to the community router.
		if r.Host == "www."+a.host {
			http.Redirect(w, r, a.origin+localPath(r.URL.RequestURI()), http.StatusPermanentRedirect)
			return
		}
		// Wildcard DNS is optional. Never share a login cookie with subdomains.
		sub, ok := strings.CutSuffix(r.Host, "."+a.host)
		if ok && validCommunity(sub) && r.URL.Path == "/" && r.Method == "GET" {
			http.Redirect(w, r, a.origin+"/s/"+sub, 302)
		} else {
			http.Error(w, "Invalid host", 421)
		}
		return
	}
	addr, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(addr)
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if a.proxy && (ip.IsLoopback() || (local != nil && local.Network() == "unix")) {
		ip = net.ParseIP(r.Header.Get("X-Real-IP"))
	}
	now := time.Now().Unix()
	var source string
	if ip != nil {
		source = a.sourceID(ip, now)
	}
	if ip == nil || !a.allow(source, r, now) {
		h.Set("Retry-After", "60")
		http.Error(w, "Please slow down.", 429)
		return
	}
	if len(r.RequestURI) > 2048 {
		http.Error(w, "Address too long", 414)
		return
	}
	// Include writes to slow readers in this bound. A discussion flood
	// cannot occupy the entire pool, even on a cold or personalized page.
	if r.Method != "POST" && (strings.HasPrefix(r.URL.Path, "/item/") || isRSS(r.URL.Path)) {
		if !a.acquireThread(r) {
			h.Set("Retry-After", "1")
			http.Error(w, "Discussions are busy. Please retry.", 503)
			return
		}
		defer func() { <-a.threads }()
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		http.Error(w, "Server busy", 503)
		return
	}

	if r.Method != "POST" && strings.HasPrefix(r.URL.Path, "/static/") {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		switch name {
		case "app.js", "proof.js", "avatar.js", "portraits.js", "pixel.js", "avatar.css", "site.css", "sky.svg", "logo.svg", "computer.svg", "reactions.svg", "coin.svg":
			b, _ := files.ReadFile("web/" + name)
			h.Set("Cache-Control", "public, max-age=3600")
			h.Set("Content-Type", mime.TypeByExtension(name[strings.LastIndexByte(name, '.'):]))
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if r.Method != "POST" {
		switch r.URL.Path {
		case "/.well-known/security.txt":
			b, _ := files.ReadFile("web/security.txt")
			if a.secure {
				b = append(bytes.Clone(b), "Canonical: "+a.origin+"/.well-known/security.txt\n"...)
			}
			h.Set("Cache-Control", "public, max-age=3600")
			h.Set("Content-Type", "text/plain; charset=utf-8")
			w.Write(b)
			return
		case "/security.txt":
			http.Redirect(w, r, "/.well-known/security.txt", http.StatusPermanentRedirect)
			return
		}
	}

	q := &request{app: a, w: w, r: r, Now: now, ip: ip, source: source}
	if err := q.handle(); err != nil {
		var p *problem
		if !errors.As(err, &p) {
			// Do not log request URLs, bodies, credentials or anonymous content.
			log.Printf("request failed (%T)", err)
			p = &problem{503, "Temporarily unavailable. Please try again."}
			// A lost Redis reply can leave the outcome unknown even
			// though the member already has the replacement key.
			if r.Method == "POST" && (r.URL.Path == "/rotate/confirm" || r.URL.Path == "/recover/confirm") {
				p.message = "We couldn’t verify the key change. Keep both keys. When the site is available, try logging in with the new key first."
			}
		}
		q.cacheKey = ""
		q.Work = nil
		q.render(p.code, &page{request: q, Title: http.StatusText(p.code), View: "error", Message: p.message})
	}
}

func (q *request) handle() error {
	blocked, err := redis.Bool(q.do("EXISTS", q.prefix+"blocked:"+q.source))
	if err != nil {
		return err
	}
	if blocked {
		return &problem{429, "This network is temporarily rate limited."}
	}
	r := q.r
	path := r.URL.Path
	if r.Method != "POST" && isRSS(path) {
		return q.rss()
	}
	sid := q.cookie("session")
	if r.Method != "POST" && sid == "" && r.URL.RawQuery == "" &&
		(path == "/" || path == "/new" || path == "/comments" || strings.HasPrefix(path, "/item/")) {
		// All workers share the same revision. An in-flight render from
		// before a removal cannot repopulate the new cache generation.
		rev, err := redis.String(q.do("GET", q.prefix+"revision"))
		if err != nil && err != redis.ErrNil {
			return err
		}
		q.cacheKey = rev + path
		if b := q.cache.lookup(q.cacheKey, q.Now); b != nil {
			q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, err := q.w.Write(b)
			return err
		}
	}
	if sid != "" && path != "/anonymous" {
		session, err := q.session(sid)
		if err != nil {
			return err
		}
		if session != nil {
			q.User, q.CSRF = session.account, session.csrf
			q.renew = r.Method == "GET" && q.Now >= session.renewAt
		}
	}
	if r.Method != "POST" && path == "/following.opml" {
		return q.opml()
	}
	// A guest form uses its own browser nonce. Anonymous redemption never
	// queries the account or includes its identifier in a Redis command.
	if q.User == nil && q.cacheKey == "" {
		owner := q.cookie("guest")
		if owner == "" && r.Method != "POST" {
			owner = token()
			q.setCookie("guest", owner, 86400)
		}
		if owner != "" {
			q.CSRF = q.sign("form", owner, "")
		}
	}
	if r.Method == "POST" {
		if r.Header.Get("Origin") != q.origin || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			return &problem{403, "Invalid request origin."}
		}
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/x-www-form-urlencoded" {
			return &problem{415, "Use the site form."}
		}
		r.Body = http.MaxBytesReader(q.w, r.Body, 32<<10)
		if err := r.ParseForm(); err != nil {
			return bad("Invalid or oversized form.")
		}
		if q.CSRF == "" || !hmac.Equal([]byte(q.CSRF), []byte(r.PostForm.Get("csrf"))) {
			return &problem{403, "Your form has expired. Reload the page."}
		}
		// A slow body must not extend an undo window or a signed ticket.
		q.Now = time.Now().Unix()
		if background(r) && q.User != nil && !q.allowReader(q.viewer(), q.Now) {
			q.w.Header().Set("Retry-After", "60")
			return &problem{429, "Please slow down."}
		}
		return q.post(path, r.PostForm)
	}
	return q.read(path)
}

func (q *request) render(code int, p *page) error {
	if q.User != nil && code == http.StatusOK {
		n, err := q.unreadReplies()
		if err != nil {
			return err
		}
		p.UnreadReplies = n
	}
	out := pageOutput{q: q, code: code}
	if err := q.pages.ExecuteTemplate(&out, "layout", p); err != nil {
		if out.started {
			// Headers are already on the wire. Never append an error page.
			panic(http.ErrAbortHandler)
		}
		if out.err != nil {
			return out.err
		}
		log.Printf("template error: %v", err)
		http.Error(q.w, "Rendering error", 500)
		return nil
	}
	if out.started {
		return nil
	}
	if err := out.start(); err != nil {
		return err
	}
	if code == http.StatusOK && q.cacheKey != "" {
		q.cache.put(q.cacheKey, q.Now, out.buf.Bytes())
	}
	q.w.Write(out.buf.Bytes())
	return nil
}

// Buffer normal pages for the guest cache and clean template errors.
// Beyond the cache limit, release the buffer and stream the rest directly.
type pageOutput struct {
	q       *request
	code    int
	buf     bytes.Buffer
	started bool
	err     error
}

func (out *pageOutput) start() error {
	if out.code == http.StatusOK && out.q.renew {
		if err := out.q.renewSession(); err != nil {
			return err
		}
	}
	out.q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	out.q.w.WriteHeader(out.code)
	out.started = true
	return nil
}

func (out *pageOutput) Write(b []byte) (int, error) {
	if !out.started {
		if out.buf.Len()+len(b) <= maxCachedPage {
			return out.buf.Write(b)
		}
		if out.err = out.start(); out.err != nil {
			return 0, out.err
		}
		if _, err := out.buf.WriteTo(out.q.w); err != nil {
			return 0, err
		}
		out.buf = bytes.Buffer{}
	}
	return out.q.w.Write(b)
}

func parseID(raw string) (int64, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || num(n) != raw {
		return 0, missing()
	}
	return n, nil
}
