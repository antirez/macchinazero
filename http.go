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
	"time"
)

const smallFormLimit = 32 << 10

// All workers serving the same UI report the same release, even after a
// restart. A deploy needs no version flag or per-request filesystem work.
var webRelease = func() string {
	h := sha256.New()
	for _, dir := range []string{"web", "locales"} {
		entries, err := files.ReadDir(dir)
		if err != nil {
			panic(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() {
				continue
			}
			data, err := files.ReadFile(dir + "/" + name)
			if err != nil {
				panic(err)
			}
			h.Write([]byte(name + "\x00"))
			h.Write(data)
		}
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:12])
}()

type problem struct {
	code    int
	message string
}

func (p *problem) Error() string { return p.message }
func bad(msg string) error       { return &problem{400, msg} }
func missing() error             { return &problem{404, "Page not found."} }

type request struct {
	*app
	w        http.ResponseWriter
	r        *http.Request
	Now      int64
	User     *account
	CSRF     string
	renew    bool
	Work     *challenge
	public   cacheRead
	lang     locale
	zone     *time.Location
	dayShift int64
	ip       net.IP
	source   string
}

func (q *request) signupNetwork() string {
	// Include the absolute hour boundary so repeated hours during a
	// fall-back are distinct, even in zones with fractional offsets.
	at := time.Unix(q.Now, 0).In(q.siteLocation())
	start := q.Now - int64(at.Minute()*60+at.Second())
	hour := num(start / 3600)
	// Preserve existing whole-hour keys across upgrades. A half-hour DST
	// change (Lord Howe Island) can place two starts in one UTC hour.
	if remainder := start % 3600; remainder != 0 {
		hour += "." + num(remainder)
	}
	return hour + ":" + q.sign("signup-network", hour, q.networkPrefix())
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
	// A login return address can include a comment fragment. Parsing it
	// as part of the HTTP request path would escape the # as %23.
	path, fragment, _ := strings.Cut(raw, "#")
	u, err := url.ParseRequestURI(path)
	if err != nil || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") ||
		strings.ContainsAny(u.Path, "\\\r\n") || u.IsAbs() || u.Host != "" {
		return "/"
	}
	if strings.HasPrefix(fragment, "c") {
		if id, err := parseID(fragment[1:]); err == nil {
			return u.RequestURI() + commentFragment(id)
		}
	}
	return u.RequestURI()
}

func scriptHash(script string) string {
	sum := sha256.Sum256([]byte(script))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

var contentSecurityPolicy = "default-src 'none'; script-src 'self' " + scriptHash(themeInit) + " " + scriptHash(justPostedInit) +
	" " + scriptHash(homeFoldInit) +
	"; worker-src 'self'; manifest-src 'self'; connect-src 'self'; img-src 'self' data:; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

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
	// A percent-encoded share can contain a full 2048-byte URL and title.
	uriLimit := 2048
	if r.Method == "GET" && r.URL.Path == "/share" {
		uriLimit = 8192
		// Keep the shared query out of referrers while preserving the login POST origin.
		h.Set("Referrer-Policy", "strict-origin")
	}
	if len(r.RequestURI) > uriLimit {
		http.Error(w, "Address too long", 414)
		return
	}
	// Hold the slot through the response write. Each rendered card needs
	// its own pixel buffer and PNG encoder. HEAD only checks visibility.
	var gate *requestGate
	switch {
	case r.Method == "POST" && (r.ContentLength < 0 || r.ContentLength > smallFormLimit ||
		r.URL.Path == "/chat/sync" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")):
		// Bound concurrent draft parsing and chat image decoding.
		gate = &a.drafts
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/card/"):
		gate = &a.cards
	case r.Method != "POST" && (strings.HasPrefix(r.URL.Path, "/item/") || isRSS(r.URL.Path) || isSitemap(r.URL.Path)):
		gate = &a.threads
	}
	if gate != nil {
		if !gate.acquire(r) {
			h.Set("Retry-After", "1")
			http.Error(w, "Server busy. Please retry.", 503)
			return
		}
		defer gate.release()
	}
	slots := a.slots
	if r.Method == "POST" && r.URL.Path == "/miniere/watch" {
		slots = a.mineStreams
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		http.Error(w, "Server busy", 503)
		return
	}

	if r.URL.Path == "/miniere/queues" || r.URL.Path == "/chat/sync" {
		h.Set("X-MZ-Release", webRelease)
	}
	if r.Method == "GET" && r.URL.Path == "/miniere/queues" {
		a.mineOccupancy(w, now)
		return
	}

	// A worker at the root can handle navigation throughout the site.
	if r.Method != "POST" && (r.URL.Path == "/sw.js" || r.URL.Path == "/static/site.webmanifest") {
		lang, err := a.siteLanguage()
		if err != nil {
			http.Error(w, "Service unavailable", 503)
			return
		}
		h.Set("Content-Language", lang.code())
		h.Set("Cache-Control", "no-cache")
		if r.URL.Path == "/static/site.webmanifest" {
			h.Set("Content-Type", "application/manifest+json")
			w.Write(a.resources(lang).manifest)
			return
		}
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(a.resources(lang).worker)
		return
	}
	if r.Method != "POST" && r.URL.Path == "/robots.txt" {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("User-agent: *\nAllow: /\n\nSitemap: " + a.origin + "/sitemap.xml\n"))
		return
	}
	if r.Method != "POST" && (r.URL.Path == "/favicon.ico" || r.URL.Path == "/apple-touch-icon.png") {
		if r.URL.Path == "/favicon.ico" {
			h.Set("Content-Type", "image/x-icon")
		} else {
			h.Set("Content-Type", "image/png")
		}
		h.Set("Cache-Control", "public, max-age=3600")
		icon, _ := files.ReadFile("web" + r.URL.Path)
		w.Write(icon)
		return
	}
	if r.Method != "POST" && strings.HasPrefix(r.URL.Path, "/static/") {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		if strings.HasPrefix(name, "launch/") && strings.HasSuffix(name, ".png") {
			b, err := files.ReadFile("web/" + name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			h.Set("Cache-Control", "public, max-age=86400")
			h.Set("Content-Type", "image/png")
			w.Write(b)
			return
		}
		switch name {
		case "chat.css", "chat.js", "chat-mentions.js", "chat-ban.js", "chat-images.js", "app.js", "passkeys.js", "install.js", "publish.js", "mentions.js", "refresh.js", "controls.js", "story.js", "preview.js", "writer.js", "writer.css", "proof.js", "avatar.js", "portraits.js", "pixel.js", "sky.js", "landscape.js",
			"miniere.ttf", "miniere.js", "miniere-art.js", "miniere-rope.js", "miniere-live.js", "miniere-chat.js", "miniere.css", "miniere.svg",
			"avatar.css", "site.css", "sky.svg", "logo.svg", "computer.svg", "reactions.svg", "coin.svg", "deleted.svg",
			"favicon.svg", "apple-touch-icon.png", "icon-192.png", "icon-512.png",
			"maskable.png", "monochrome.png", "rss.png", "social.png":
			h.Set("Cache-Control", "public, max-age=3600")
			h.Set("Content-Type", mime.TypeByExtension(name[strings.LastIndexByte(name, '.'):]))
			lang := english
			if r.URL.Query().Get("lang") == "it" {
				lang = italian
			}
			b, localized := a.resources(lang).scripts[name]
			if localized {
				h.Set("Content-Language", lang.code())
			} else {
				b, _ = files.ReadFile("web/" + name)
			}
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
		return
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
		q.public.path = ""
		q.Work = nil
		// A passkey provider can still offer a revoked credential. Keep the
		// original destination and let the member sign in without retrying it.
		if r.URL.Path == "/login" && p.message == passkeyFailure {
			q.render(p.code, &page{request: q, View: "login", Path: "/login", Title: q.lang.text("title.log_in"),
				Message: q.lang.text("passkey.login_failed"), Return: localPath(r.PostForm.Get("next"))})
			return
		}
		if wait, ok := err.(postCooldown); ok {
			p.message = wait.message(q.lang)
		} else if p.message == "Daily earning limit reached." {
			p.message = q.lang.text("notice.daily_earning_limit", q.ZoneLabel())
		} else {
			p.message = q.lang.problem(p.message)
		}
		if q.publicationRequest() || r.URL.Path == "/chat/sync" || strings.HasPrefix(r.URL.Path, "/chat/image/") || r.URL.Path == "/passkeys/options" || r.URL.Path == "/passkeys/add" {
			http.Error(w, p.message, p.code)
			return
		}
		q.render(p.code, &page{request: q, Title: q.lang.problem(http.StatusText(p.code)), View: "error", Message: p.message})
	}
}

func (q *request) handle() error {
	r := q.r
	path := r.URL.Path
	// Item and sitemap paths are ASCII. Reject escaped aliases before the RSS
	// router and guest cache see the decoded path.
	if (strings.HasPrefix(path, "/item/") || isSitemap(path)) && r.URL.EscapedPath() != path {
		return missing()
	}
	if r.Method != "POST" && isSitemap(path) {
		return q.sitemap()
	}
	sid := q.cookie("session")
	rss := r.Method != "POST" && isRSS(path)
	var index string
	if rss {
		var err error
		index, err = rssIndex(path)
		if err != nil {
			return err
		}
	} else if r.Method != "POST" && sid == "" && r.URL.RawQuery == "" && q.cookie("duplicate") == "" {
		index = guestIndex(path)
	}
	if err := q.checkAccess(index); err != nil {
		return err
	}
	if r.Method != "POST" && strings.HasPrefix(path, "/card/") {
		return q.card()
	}
	if rss {
		return q.rss(index)
	}
	if q.public.path != "" {
		if b := q.cache.lookup(&q.public, q.Now); b != nil {
			q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, err := q.w.Write(b)
			return err
		}
	}
	if path == "/anonymous" || path == "/anonymous/comment" {
		q.w.Header().Set("X-Robots-Tag", "noindex")
	} else if sid != "" {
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
	if q.User == nil && q.public.path == "" {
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
		upload := media == "multipart/form-data" && path == "/chat/sync" && q.room != nil
		if upload && q.User == nil {
			return &problem{http.StatusUnauthorized, "Sign in to join Home chat."}
		}
		if !upload && media != "application/x-www-form-urlencoded" {
			return &problem{415, "Use the site form."}
		}
		// One four-byte Unicode character can take twelve bytes on the
		// wire. Reserve the larger budget only for story forms.
		limit := int64(smallFormLimit)
		if (q.User != nil && (path == "/submit" || path == "/edit")) || path == "/anonymous" {
			limit += 12 * storyTextLimit
		}
		var err error
		if upload {
			r.Body = http.MaxBytesReader(q.w, r.Body, chatUploadLimit)
			err = r.ParseMultipartForm(chatUploadLimit)
		} else {
			r.Body = http.MaxBytesReader(q.w, r.Body, limit)
			err = r.ParseForm()
		}
		if err != nil {
			return bad("Invalid or oversized form.")
		}
		if q.CSRF == "" || !hmac.Equal([]byte(q.CSRF), []byte(r.PostForm.Get("csrf"))) {
			return &problem{403, "Your form has expired. Reload the page."}
		}
		if q.User.needsCommentRules() && !allowedBeforeAcceptance(r) {
			return &problem{403, "Please open Home and accept the posting rules to continue."}
		}
		// A slow body must not extend an undo window or a signed ticket.
		q.Now = time.Now().Unix()
		if background(r) && q.User != nil && !q.allowReader(q.viewer(), path, q.Now) {
			q.w.Header().Set("Retry-After", "60")
			return &problem{429, "Please slow down."}
		}
		if path == "/miniere/move" || path == "/miniere/watch" {
			return q.mineLive(r.PostForm, path == "/miniere/watch")
		}
		if path == "/chat/sync" && q.room != nil {
			return q.chatSync(r.PostForm)
		}
		if path == "/miniere/chat" {
			return q.mineChat(r.PostForm)
		}
		if path == "/miniere" || path == "/miniere/poll" {
			return q.playMine(r.PostForm)
		}
		return q.post(path, r.PostForm)
	}
	if q.User.needsCommentRules() && !allowedBeforeAcceptance(r) {
		return q.render(http.StatusOK, &page{request: q, View: "comment-policy",
			Title: q.lang.text("title.posting_rules"), Path: "/account/comments", Return: localPath(r.URL.RequestURI())})
	}
	if id, ok := strings.CutPrefix(path, "/chat/image/"); ok && q.room != nil {
		return q.chatImage(id)
	}
	if path == "/chat" && q.room != nil {
		if q.User == nil {
			return q.loginRedirect()
		}
		if _, err := q.chatAccess("-", "", ""); err != nil {
			return err
		}
		return q.render(http.StatusOK, &page{request: q, View: "chat", Path: path, Title: q.lang.text("layout.home_chat")})
	}
	if path == "/miniere" {
		return q.minePage()
	}
	if path == "/miniere/leaderboard" {
		return q.mineLeaderboard()
	}
	return q.read(path)
}

// Keep access to the rules, privacy requests and account closure independent
// of acceptance. A page left open before the change cannot bypass the gate.
func allowedBeforeAcceptance(r *http.Request) bool {
	switch r.URL.Path {
	case "/account/cards", "/privacy", "/privacy/contact", "/privacy/requests", "/about", "/activity",
		"/account/export", "/account/delete", "/account/deleted", "/delete", "/anonymize", "/logout":
		return true
	case "/passkeys/options":
		target := r.PostForm.Get("target")
		return r.Method == "POST" && (target == "/account/export" || target == "/account/delete" || target == "/logout")
	case "/account/comments":
		return r.Method == "POST"
	case "/miniere/move", "/miniere/watch", "/miniere/chat", "/miniere/poll", "/miniere":
		// Let existing matches finish, without allowing new ones.
		return r.Method == "POST" && r.PostForm.Get("op") != "join" && r.PostForm.Get("op") != "practice"
	}
	return false
}

func (q *request) render(code int, p *page) error {
	if q.User != nil && q.User.HasPasskeys {
		switch p.View {
		case "account", "founders", "link", "comment-policy", "delete-account":
			keys, err := q.loadPasskeys(q.User)
			if err != nil {
				return err
			}
			// Keep passkeys for a previous hostname removable by access key.
			p.Passkeys, p.ConfirmPasskey = keys.records, keys.canConfirm()
		}
	}
	if q.User != nil && (code == http.StatusOK || p.View == "submit") && p.Offer == nil {
		if err := p.navigation(); err != nil {
			return err
		}
	}
	out := pageOutput{q: q, code: code}
	if p.View == "thread" {
		select {
		case out.buf = <-discussionBuffers:
		default:
		}
		defer out.recycle()
	}
	if err := p.writeHTML(&out); err != nil {
		if out.started {
			// Headers are already on the wire. Never append an error page.
			panic(http.ErrAbortHandler)
		}
		if out.err != nil {
			return out.err
		}
		log.Printf("template error: %v", err)
		http.Error(q.w, q.lang.problem("Rendering error"), 500)
		return nil
	}
	if out.started {
		return nil
	}
	if err := out.start(); err != nil {
		return err
	}
	if code == http.StatusOK && q.public.path != "" {
		q.cache.put(q.public, q.Now, out.buf.Bytes())
	}
	q.w.Write(out.buf.Bytes())
	return nil
}

// A long thread can grow a megabyte buffer several times per request.
// Reuse a bounded number across discussions. Cache insertion copies the
// bytes, and ResponseWriter.Write consumes its argument before returning.
var discussionBuffers = make(chan bytes.Buffer, 4)

func (out *pageOutput) recycle() {
	if out.buf.Cap() == 0 || out.buf.Cap() > maxCachedPage {
		return
	}
	clear(out.buf.Bytes()) // Do not retain private form tokens between requests.
	out.buf.Reset()
	select {
	case discussionBuffers <- out.buf:
	default:
	}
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
