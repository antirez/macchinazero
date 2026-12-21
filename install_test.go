package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestInstallAssets(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	home := getPage(t, a, "/", 200, nil)
	if !strings.Contains(home.Header().Get("Content-Security-Policy"), "manifest-src 'self'") ||
		!strings.Contains(home.Body.String(), `rel="manifest" href="/static/site.webmanifest"`) {
		t.Fatal("missing or blocked manifest")
	}
	w := getPage(t, a, "/static/site.webmanifest", 200, nil)
	if w.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatal("manifest MIME type")
	}
	var m struct {
		ID, Scope, Display string
		Start              string `json:"start_url"`
		Icons              []struct{ Src, Sizes, Purpose string }
		Shortcuts          []struct{ URL string }
	}
	must(t, json.Unmarshal(w.Body.Bytes(), &m))
	if m.ID != "/" || m.Scope != "/" || m.Start != "/" || m.Display != "standalone" || len(m.Shortcuts) != 4 {
		t.Fatal("unexpected manifest")
	}
	if !strings.Contains(home.Body.String(), `rel="apple-touch-icon" sizes="180x180" href="/apple-touch-icon.png"`) {
		t.Fatal("missing root Apple touch icon")
	}
	for _, path := range []string{"/miniere", "/miniere/leaderboard"} {
		html := getPage(t, a, path, 200, nil).Body.String()
		for _, asset := range []string{`rel="manifest" href="/static/site.webmanifest"`, `href="/apple-touch-icon.png"`, `src="/static/install.js?v=`, `href="/static/miniere.svg"`} {
			if !strings.Contains(html, asset) {
				t.Errorf("%s missing %s", path, asset)
			}
		}
		if strings.Contains(html, `src="/static/app.js`) {
			t.Fatal("Miniere must not load the discussion UI")
		}
	}
	sizes := map[string]int{"/apple-touch-icon.png": 180, "/static/apple-touch-icon.png": 180, "/static/rss.png": 96}
	for _, icon := range m.Icons {
		n := 512
		if icon.Src == "/static/icon-192.png" {
			n = 192
		}
		if icon.Sizes != fmt.Sprintf("%dx%d", n, n) {
			t.Fatal(icon)
		}
		sizes[icon.Src] = n
	}
	if len(sizes) != 7 {
		t.Fatal("missing icons")
	}
	for path, size := range sizes {
		res := getPage(t, a, path, 200, nil)
		cfg, err := png.DecodeConfig(bytes.NewReader(res.Body.Bytes()))
		must(t, err)
		if cfg.Width != size || cfg.Height != size || res.Header().Get("Content-Type") != "image/png" {
			t.Fatal(path)
		}
	}
	getPage(t, a, "/favicon.ico", 200, nil)
	getPage(t, a, "/static/favicon.svg", 200, nil)
}

func TestInstallDiscovery(t *testing.T) {
	for _, lang := range []locale{english, italian} {
		a, err := newApp(testStore(t), "https://example.test")
		must(t, err)
		must(t, a.initLanguage(lang))
		body := getPage(t, a, "/", 200, nil).Body.String()
		for _, want := range []string{`id="install" type="button" hidden`, lang.text("install.action"), lang.text("install.home")} {
			if !strings.Contains(body, want) {
				t.Fatalf("missing install UI %q", want)
			}
		}
	}
}

func TestAppleLaunchImages(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	script := getPage(t, a, "/static/install.js", 200, nil).Body.String()
	if !strings.Contains(script, "apple-touch-startup-image") || !strings.Contains(script, `"1170x2532"`) {
		t.Fatal("missing startup images in the installation script")
	}
	images, err := files.ReadDir("web/launch")
	must(t, err)
	for _, image := range images {
		path := "/static/launch/" + image.Name()
		r := getPage(t, a, path, 200, nil)
		cfg, err := png.DecodeConfig(r.Body)
		must(t, err)
		if r.Header().Get("Content-Type") != "image/png" || image.Name() != fmt.Sprintf("%dx%d.png", cfg.Width, cfg.Height) {
			t.Errorf("incorrect launch image %s", path)
		}
		if !strings.Contains(script, fmt.Sprintf(`"%dx%d"`, cfg.Height, cfg.Width)) {
			t.Errorf("missing other orientation of %s", path)
		}
	}
	getPage(t, a, "/static/launch/1x1.png", 404, nil)
}

func TestAppRefresh(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	if !strings.Contains(getPage(t, a, "/", 200, nil).Body.String(), `id="refresh" class="link" type="button" hidden`) {
		t.Fatal("expected a refresh control hidden until standalone mode is detected")
	}
	getPage(t, a, "/static/refresh.js", 200, nil)
	for _, test := range []struct {
		method, view, draft string
		want                bool
	}{
		{"GET", "thread", "", true},
		{"GET", "thread", "unsent", false},
		{"POST", "thread", "", false},
		{"GET", "submit", "", false},
		{"GET", "recover", "", false},
	} {
		p := page{request: &request{r: httptest.NewRequest(test.method, "/", nil)}, View: test.view, Draft: test.draft}
		if p.CanRefresh() != test.want {
			t.Errorf("unexpected refresh eligibility for %+v", test)
		}
	}
}

func TestOfflineWorker(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	w := getPage(t, a, "/sw.js", 200, nil)
	if w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
		w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Set-Cookie") != "" {
		t.Fatal("expected a public, revalidatable service worker")
	}
	if !strings.Contains(getPage(t, a, "/static/install.js", 200, nil).Body.String(), "register('/sw.js')") {
		t.Fatal("missing service worker registration")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	// Exercise the exact worker served by Go with and without navigation preload.
	const test = `
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const self = {location:{origin:"https://example.test"}, addEventListener(type, fn){this[type]=fn}};
let calls = 0;
const network = {status:404};
class Response {
  constructor(body, options) {this.body = body; Object.assign(this,options)}
}
require("node:vm").runInNewContext(require("node:fs").readFileSync(0,"utf8"), {
  self, URL, Response, fetch:async () => {if (++calls > 1) throw Error("offline"); return network}
});
function navigate(overrides={}, preloadResponse) {
  let response;
  const request = {url:self.location.origin+"/item/1", mode:"navigate", destination:"document", method:"GET", ...overrides};
  self.fetch({request, preloadResponse, respondWith:r=>response=r});
  return response;
}
(async () => {
  for (const change of [{method:"POST"}, {mode:"cors"}, {destination:"iframe"}, {url:"https://other.test/"}]) {
    assert.equal(navigate(change), undefined);
  }
  const busy = {status:503};
  assert.equal(await navigate({},Promise.resolve(busy)),busy);
  assert.equal(calls,0);
  assert.equal(await navigate(),network);
  const offline = await navigate();
  assert.equal(offline.status,503);
  assert.equal(offline.headers["Cache-Control"],"no-store");
  assert.match(offline.body,/location\.reload\(\)/);
  assert.match(offline.body,/name="color-scheme" content="light dark"/);
  assert.match(offline.body,/name="theme-color" content="#14151d" media="\(prefers-color-scheme: dark\)"/);
  assert.doesNotMatch(offline.body,/\b(?:src|href)=/);
  for (const [,text] of offline.body.matchAll(/<(?:style|script)>(.*?)<\/(?:style|script)>/gs)) {
    const hash = crypto.createHash("sha256").update(text).digest("base64");
    assert(offline.headers["Content-Security-Policy"].includes("sha256-"+hash));
  }
  const failed = await navigate({}, Promise.reject(Error("offline")));
  assert.equal(failed.body,offline.body);
  assert.equal(calls,2);
})().catch(err=>{console.error(err);process.exitCode=1});
`
	cmd := exec.Command("node", "-e", test)
	cmd.Stdin = w.Body
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestReturnUpdates(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	now := time.Now().Unix()
	post := &item{content: content{Title: "First story", Text: "Question"}}
	_, err = s.insert(post, "writer", "", "", now)
	must(t, err)
	for path, feed := range map[string]string{"/": "new", "/new": "new", "/comments": "comments", post.Permalink(): "thread:1"} {
		doc := getPage(t, a, path, 200, nil).Body.String()
		if !strings.Contains(doc, `data-updates="/updates?feed=`+feed+`&amp;after=`) {
			t.Errorf("wrong update feed for %s", path)
		}
	}
	insert := func(it *item) {
		_, err := s.insert(it, "writer", "", "", now)
		must(t, err)
	}
	insert(&item{Root: post.ID, Parent: post.ID, content: content{Text: "A reply"}})
	insert(&item{content: content{Title: "Another post", Text: "Second story"}})
	insert(&item{Root: post.ID, Parent: post.ID, content: content{Text: "Another reply"}})
	_, err = s.do("HSET", s.prefix+"i:2", "status", "removed")
	must(t, err)
	for feed, want := range map[string]string{"new": "1", "thread:1": "1", "thread:3": "0", "new:retro": "0"} {
		w := getPage(t, a, "/updates?feed="+feed+"&after=1", 200, nil)
		if got := w.Body.String(); got != want {
			t.Errorf("%s got %s want %s", feed, got, want)
		}
	}
	for _, feed := range []string{"following", "thread:01", "thread:1:replies", "saved:writer", "new:foo:bar", "alerts:writer"} {
		getPage(t, a, "/updates?feed="+feed+"&after=0", 404, nil)
	}
	// A recently hidden reply must not push an older live reply out of
	// the count. Once 51 are visible the notice can use a lower bound.
	for range 50 {
		insert(&item{Root: post.ID, Parent: post.ID, content: content{Text: "One more reply"}})
	}
	_, err = s.do("HSET", s.prefix+"i:54", "status", "removed")
	must(t, err)
	for _, want := range []string{"50", "50+"} {
		got := getPage(t, a, "/updates?feed=thread:1&after=1", 200, nil).Body.String()
		if got != want {
			t.Fatalf("visible update count %q, want %q", got, want)
		}
		insert(&item{Root: post.ID, Parent: post.ID, content: content{Text: "Another reply"}})
	}
}

func TestIncomingShare(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "reader")
	q := authorRequest(t, s, "reader", time.Now().Unix())
	must(t, q.login("reader", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for _, lang := range []locale{english, italian} {
		var m struct {
			Target struct {
				Action, Method string
				Params         map[string]string
			} `json:"share_target"`
		}
		must(t, json.Unmarshal(q.resources(lang).manifest, &m))
		if m.Target.Action != "/share" || m.Target.Method != "GET" {
			t.Fatal(m.Target)
		}
		for _, k := range []string{"title", "url", "text"} {
			if m.Target.Params[k] != k {
				t.Fatal(m.Target.Params)
			}
		}
	}
	const link = "https://example.org/article?a=1&b=2#p"
	for _, args := range []url.Values{
		{"url": {link}, "text": {"Private text"}},
		{"text": {"Private text\n" + link}},
	} {
		args.Set("title", "A <title>\nwith quotes")
		path := "/share?" + args.Encode()
		w := getPage(t, q.app, path, 200, cookie)
		doc := w.Body.String()
		if w.Header().Get("Referrer-Policy") != "strict-origin" || !strings.Contains(doc, `value="A &lt;title&gt; with quotes"`) ||
			!strings.Contains(doc, `value="https://example.org/article?a=1&amp;b=2#p"`) ||
			!strings.Contains(doc, `action="/submit"`) || strings.Contains(doc, "Private text") {
			t.Fatal("only the title and link should reach the submit form")
		}
		guest := getPage(t, q.app, path, 200, nil).Body.String()
		if !strings.Contains(guest, `name="next" value="/share?`) || strings.Contains(guest, "Private") {
			t.Fatal("missing or unsafe login return")
		}
	}
	for _, raw := range []string{"javascript:alert(1)", "https://user:pass@example.org", "https://one.test https://two.test"} {
		w := getPage(t, q.app, "/share?text="+url.QueryEscape(raw), 200, cookie)
		if !strings.Contains(w.Body.String(), english.text("story_form.invalid_share")) {
			t.Fatal("accepted invalid share", raw)
		}
	}
	balance(t, s, "reader", 4096)
}
