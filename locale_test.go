package main

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSiteLanguage(t *testing.T) {
	s, now, key := moderatorFixture(t)
	ownerKey := founder(t, s, "second")
	must(t, s.initLanguage(italian))
	must(t, s.initLanguage(english))
	other, err := newApp(s, "https://example.test")
	must(t, err)
	check := func(l string) {
		t.Helper()
		for _, path := range []string{"/", "/new", "/comments", "/about", "/miniere", "/miniere/leaderboard", "/sw.js"} {
			w := getPage(t, other, path, 200, nil)
			if w.Header().Get("Content-Language") != l || path != "/sw.js" && !strings.Contains(w.Body.String(), `<html lang="`+l+`"`) {
				t.Fatalf("expected %s on %s", l, path)
			}
		}
	}
	check("it")
	getPage(t, other, "/rss", 200, nil)
	member := func(name, secret string, allowed bool) (*request, *http.Cookie) {
		t.Helper()
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, secret))
		cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
		page := getPage(t, q.app, "/account", 200, cookie).Body.String()
		if strings.Contains(page, `action="/account/language"`) != allowed {
			t.Fatalf("incorrect permissions for %s", name)
		}
		return q, cookie
	}
	post := func(q *request, c *http.Cookie, lang string, want int) {
		t.Helper()
		form := url.Values{"language": {lang}, "csrf": {q.CSRF}}
		r := httptest.NewRequest("POST", q.origin+"/account/language", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", q.origin)
		r.AddCookie(c)
		w := httptest.NewRecorder()
		q.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d", q.viewer(), w.Code, want)
		}
	}
	// A community founder, a Home admin, a community admin and a regular member.
	_, err = s.run(accounts, "register", now, "franca", digest(key), token(), "franca", "franca", 192)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:franca", "mod:music", 1)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:david", "mod:", 1)
	must(t, err)
	for _, name := range []string{"alice", "david", "franca", "elena"} {
		q, c := member(name, key, false)
		post(q, c, "en", 403)
	}
	check("it")
	q, c := member("second", ownerKey, true)
	csrf := q.CSRF
	q.CSRF = ""
	post(q, c, "en", 403)
	q.CSRF = csrf
	post(q, c, "de", 400)
	check("it")
	post(q, c, "en", 303)
	check("en")
	if rss := getPage(t, other, "/rss", 200, nil).Body.String(); !strings.Contains(rss, "<language>en</language>") {
		t.Error("stale RSS language")
	}
	if sw := getPage(t, other, "/sw.js", 200, nil).Body.String(); strings.Contains(sw, "Sei offline") {
		t.Error("stale offline page")
	}
	if !strings.Contains(getPage(t, other, "/modlog", 200, nil).Body.String(), "changed the site language to") {
		t.Fatal("missing log entry")
	}
	post(q, c, "it", 303)
	check("it")
	if log := getPage(t, other, "/modlog", 200, nil).Body.String(); !strings.Contains(log, italian.text("site.changed")) {
		t.Fatal("missing translated log entry")
	}
	_, err = s.do("HDEL", s.prefix+"u:second", "mod")
	must(t, err)
	if err := q.setLanguage(english); err == nil {
		t.Fatal("stale founder grant accepted")
	}
	check("it")
}

func TestItalianTimes(t *testing.T) {
	for diff, want := range map[int64]string{0: "adesso", 60: "1 min fa", 180: "3 min fa", 3600: "1 ora fa", 10800: "3 ore fa", 86400: "1 giorno fa", 172800: "2 giorni fa"} {
		if got := (&request{lang: italian, Now: diff}).Age(0); got != want {
			t.Errorf("%d: %s", diff, got)
		}
	}
	if got := (&request{lang: italian}).DateTime(time.Date(2026, 12, 16, 15, 4, 0, 0, time.UTC).Unix()); got != "16 dic 2026, 15:04 UTC" {
		t.Fatal(got)
	}
}

func TestCatalogs(t *testing.T) {
	// Templates can render rarely reached branches long after startup.
	placeholders := regexp.MustCompile(`%[ds]`)
	for key, en := range englishText {
		it := italianText[key]
		if en == "" || it == "" {
			t.Errorf("missing text for %q", key)
		}
		if !slices.Equal(placeholders.FindAllString(en, -1), placeholders.FindAllString(it, -1)) {
			t.Errorf("format mismatch for %q", key)
		}
	}
	for key := range italianText {
		if englishText[key] == "" {
			t.Errorf("unknown translation %q", key)
		}
	}
	paths, err := fs.Glob(files, "web/*.html")
	must(t, err)
	messages := regexp.MustCompile(`\bt "([.a-z_0-9]+)"`)
	for _, path := range paths {
		page, err := files.ReadFile(path)
		must(t, err)
		for _, m := range messages.FindAllSubmatch(page, -1) {
			if englishText[string(m[1])] == "" {
				t.Errorf("%s: unknown template message %s", path, m[1])
			}
		}
	}
	for _, lang := range []locale{english, italian} {
		resources, err := buildResources(lang)
		must(t, err)
		for name, script := range resources.scripts {
			if bytes.Contains(script, []byte("/*t:")) {
				t.Errorf("%s: unresolved script message", name)
			}
		}
	}
}

func TestLanguageSurfaces(t *testing.T) {
	db := testStore(t)
	founder(t, db, "writer")
	a, err := newApp(db, "https://example.test")
	must(t, err)
	// A pre-localization database and a reader-supplied language both default to English.
	r := httptest.NewRequest("GET", a.origin+"/?lang=it", nil)
	r.Header.Set("Accept-Language", "it")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Header().Get("Content-Language") != "en" || !strings.Contains(w.Body.String(), `<html lang="en"`) {
		t.Fatal("reader changed the site language")
	}
	if err = db.initLanguage(locale("fr")); err == nil {
		t.Fatal("unsupported installation language accepted")
	}
	must(t, db.initLanguage(italian))
	now := time.Now().Unix()
	story := &item{content: content{Title: "Save", Text: "Link copied"}}
	_, err = db.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Page not found."}}
	_, err = db.insert(comment, "writer", "", "", now)
	must(t, err)
	check := func(path string, status int, lang string, wants ...string) string {
		t.Helper()
		w := getPage(t, a, path, status, nil)
		if w.Header().Get("Content-Language") != lang {
			t.Errorf("%s: expected %s", path, lang)
		}
		body := w.Body.String()
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", path, want)
			}
		}
		return body
	}
	home := check("/", 200, "it", `lang="it"`, `property="og:locale" content="it_IT"`, `"inLanguage":"it"`, "Notizie e discussioni dalla comunità hacker italiana.", `&amp;lang=it`, "Recenti")
	// Both pickers use the rendered labels for the current theme and its tooltip.
	for _, label := range []string{`aria-label="Tema"`, "Sistema</button>", "Chiaro</button>", "Scuro</button>"} {
		if strings.Count(home, label) != 2 {
			t.Errorf("expected %q in both theme pickers", label)
		}
	}
	// Three strings matching UI, JS and validation messages are user content here.
	check(story.Permalink(), 200, "it", `<title>Save · Macchina Zero</title>`, "Link copied", "Page not found.", "Rispondi", "Comprimi conversazione", "Accedi per votare a favore", "1 commento")
	check("/rss", 200, "it", "<language>it</language>", "Ultimi post", "<title>Save</title>")
	check("/comments/rss", 200, "it", "Ultimi commenti", "writer su Save")
	check("/sw.js", 200, "it", "Sei offline", "Riprova")
	check("/static/site.webmanifest", 200, "it", `"lang":"it"`, "Recenti", "Risposte", "Seguiti", "Pubblica")
	check("/static/controls.js?lang=it", 200, "it", "Espandi conversazione", "Segnala post", "Invia segnalazione · Gratis", "Invia segnalazione · 1 streetcred")
	check("/static/controls.js", 200, "en", "Expand branch", "Report story")
	check("/static/preview.js?lang=it", 200, "it", "writer.js?v=", "&lang=it", "Anteprima in tempo reale")
	check("/static/avatar.js?lang=it", 200, "it", "pixel.js?v=", "&lang=it", "Modifica avatar")
	check("/search", 200, "it", "Cerca per parola chiave", "<code>site:</code>Post da un sito", "<code>author:</code>Post di un utente")
	check("/search?q=site:", 400, "it", "Inserisci un dominio come site:example.com")
	check("/search?q=author:", 400, "it", "Inserisci un nome utente come author:marta")
	check("/search?q=author:writer", 200, "it", "Save", "1 commento")
	check("/u/writer?show=stories", 200, "it", "Post di writer", "Mostra tutto", "Save")
	check("/u/writer?show=comments", 200, "it", "Commenti di writer", "Page not found.")
	check("/about", 200, "it", `href="/miniere/leaderboard"`, "Solo i fondatori della Home possono unire post di community diverse", "La classifica di Miniere", "Trivella e Meteore si sbloccano", "160 caratteri ciascuno",
		"Hai 45 secondi per sparare", "un compagno online gioca al tuo posto", "tre dei tuoi turni di fila mentre sei offline")
	check("/privacy", 200, "it", "24 dicembre 2026", "Gli admin e i fondatori della Home possono esaminare i casi di tutte le community.", "lo storico delle partite online", "gli ultimi 100 messaggi")
	game := check("/miniere", 200, "it", "Come si gioca", "Allenati con la CPU", "miniere.js?v=", "&amp;lang=it",
		"un anello bianco evidenzia il tuo avatar", "Un anello blu indica dove puoi agganciarti", "Hai 45 secondi per sparare",
		`aria-label="Teletrasporto"`, "Ogni squadra può usare il portale una sola volta per partita.",
		`aria-label="Classifica"`, "Morte improvvisa.", "Attacchi aerei.", "Trascina di lato per camminare",
		`aria-label="Apri la chat della partita"`, "Rompi il ghiaccio!", "Entrambe le squadre possono leggere i tuoi messaggi.",
		`data-duel="Scrivi in chat" data-teams="Scrivi a tutti"`, "Il conto alla rovescia indica quanto manca")
	check("/miniere/leaderboard", 200, "it", "Classifica di Miniere", "Come funziona l’Elo", "Qui compariranno i primi minatori")
	_, err = db.do("ZADD", db.prefix+"miniere:1:elo", 1216, "writer")
	must(t, err)
	check("/miniere/leaderboard", 200, "it", `aria-label="Vittorie">V`, `aria-label="Pareggi">P`, `aria-label="Sconfitte">S`, `href="/u/writer"`, "<td>1216</td>")
	module := check("/static/miniere.js?lang=it", 200, "it", "Tocca a te", "Il tempo del turno continua a scorrere.", "Disponibile dal quarto round", "Inverti la direzione di arrivo delle meteore",
		"Teletrasporto in corso", "Tocca Vai", "Scegli una sporgenza libera.",
		"Mostra le squadre", "Unisciti a una partita o creane una", "Tempo scaduto. Ora tocca a %s.")
	check("/static/miniere.js", 200, "en", "Your turn", "The turn clock keeps running.", "Available in round 4", "Reverse meteor approach", "Space to teleport")
	chat := regexp.MustCompile(`miniere-chat\.js\?v=[0-9]+&lang=it`).FindString(module)
	if chat == "" || !strings.Contains(game, strings.ReplaceAll(chat, "&", "&amp;")) {
		t.Fatal("Miniere must preload the same localized chat module it imports")
	}
	check("/static/"+chat, 200, "it", "Bozza salvata", "La chat si cancella tra", "Aspetta qualche secondo.", " (tu)")
	check("/static/miniere-chat.js", 200, "en", "Draft kept", "Auto-delete in", "Wait a few seconds.", " (you)")
	if got := italian.problem("Send a single line of up to 160 characters."); got != "Scrivi su una sola riga, fino a 160 caratteri." {
		t.Fatal(got)
	}
	if got := italian.problem("Air strikes unlock in round 4."); got != "Gli attacchi aerei si sbloccano al quarto round." {
		t.Fatal(got)
	}
	check("/item/999999", 404, "it", "Pagina non trovata.")
	if got := italian.problem("Not enough streetcred."); got != "Non hai abbastanza streetcred." {
		t.Fatal(got)
	}
	if got := italian.problem("No translation yet"); got != "No translation yet" {
		t.Fatal(got)
	}
}

func TestItalianCommentPolicy(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := policyThread(t, s, now-deleteWindow-480)
	must(t, s.initLanguage(italian))
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	check := func(path, want string) {
		t.Helper()
		if !strings.Contains(getPage(t, q.app, path, 200, session).Body.String(), want) {
			t.Errorf("%s: missing %q", path, want)
		}
	}
	check("/", "Regole di pubblicazione")
	check("/item/1/policy_test", "Accetta e continua")
	check("/account/delete", "Eliminiamo i commenti precedenti")
	check("/anonymize?id=3", "La rimozione è definitiva e gratuita.")
	check("/privacy", "Se non hai ancora accettato le regole dei 7 giorni")
	must(t, q.post("/account/comments", url.Values{"accept": {"v2"}}))
	// A concurrent deletion may already have loaded the pre-acceptance account.
	err := s.retireAccount(q.User, now, "")
	refused(t, err)
	if got := italian.problem(err.Error()); got != "Le regole di pubblicazione sono cambiate. Rivedi le condizioni di eliminazione dell’account." {
		t.Errorf("stale account deletion warning: %q", got)
	}
	check("/account/delete", "Tutti i tuoi commenti resteranno pubblici")
	check("/item/1/policy_test", "Rimuovi il mio nome")
}

func TestItalianDuplicateDraft(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	link := "https://example.test/article"
	hash, err := linkKey(link)
	must(t, err)
	story := &item{content: content{Title: "The original", URL: link}}
	_, err = s.insert(story, "david", hash, "", now)
	must(t, err)
	q := authorRequest(t, s, "elena", now+1)
	q.lang, q.CSRF = italian, token()
	q.r = httptest.NewRequest("POST", "/submit", nil)
	must(t, q.post("/submit", url.Values{
		"title": {"A different title"}, "url": {link}, "text": {"Save"}, "byline": {"anonymous"},
	}))
	cookies := q.w.(*httptest.ResponseRecorder).Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected a private draft receipt")
	}
	q.r = httptest.NewRequest("GET", story.Permalink(), nil)
	q.r.AddCookie(cookies[0])
	q.w = httptest.NewRecorder()
	must(t, q.read(story.Permalink()))
	body := q.w.(*httptest.ResponseRecorder).Body.String()
	for _, want := range []string{"Questo link è già stato pubblicato qui.", "Pubblica a parte in forma anonima",
		"Usa il mio nome utente", "Commenta come elena", "The original", ">Save</textarea>"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in duplicate discussion", want)
		}
	}
}

func TestItalianModerationNotices(t *testing.T) {
	s, now, key := moderatorFixture(t)
	must(t, s.initLanguage(italian))
	must(t, s.initTimeZone("Europe/Rome"))
	a := authorRequest(t, s, "alice", now)
	a.lang, a.CSRF = italian, token()
	must(t, a.login("alice", key))
	mod := a.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	d := authorRequest(t, s, "david", now)
	must(t, d.login("david", key))
	member := d.w.(*httptest.ResponseRecorder).Result().Cookies()[0]

	form := getPage(t, a.app, "/cards?sub=music&name=david", 200, mod).Body.String()
	if !strings.Contains(form, `value="minutes">minuti`) {
		t.Fatal("localized duration missing or changed the submitted unit")
	}
	postCard(t, a, offerCard(t, a, "music", "david", "red", "custom", 0))
	if !strings.Contains(getPage(t, d.app, "/", 200, member).Body.String(), "Hai un avviso di moderazione") {
		t.Fatal("missing moderation notice")
	}
	rome, err := s.locationFor("Europe/Rome")
	must(t, err)
	expires := (&request{lang: italian, zone: rome}).DateTime(now + 17*60)
	profile := getPage(t, a.app, "/u/david?show=comments", 200, mod).Body.String()
	if !strings.Contains(profile, "Sospensione fino al "+expires) || !strings.Contains(profile, "Vedi cronologia (1)") || strings.Contains(profile, "Private detail") {
		t.Fatal("incorrect private moderation summary")
	}
	mine := getPage(t, d.app, "/account/cards", 200, member).Body.String()
	for _, want := range []string{"Cartellino rosso", "Molestie", "Fino al " + expires, "Invia ricorso"} {
		if !strings.Contains(mine, want) {
			t.Errorf("missing %q in private notice", want)
		}
	}
	public := getPage(t, a.app, "/modlog?sub=music", 200, nil).Body.String()
	if !strings.Contains(public, "17 minuti") || !strings.Contains(public, "Molestie") || strings.Contains(public, "Private detail") {
		t.Error("incorrect public moderation summary")
	}
}

func TestItalianDeletedProfile(t *testing.T) {
	s, now, key := moderatorFixture(t)
	must(t, s.initLanguage(italian))
	_, err := s.do("HSET", s.prefix+"u:elena", "mod:", "admin")
	must(t, err)
	d := authorRequest(t, s, "david", now)
	must(t, s.retireAccount(d.User, now, ""))
	for _, name := range []string{"alice", "elena"} {
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, key))
		session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
		body := getPage(t, q.app, "/u/david", 404, session).Body.String()
		if name == "elena" {
			if !strings.Contains(body, "L’account di david è stato eliminato.") || !strings.Contains(body, "Solo gli admin e i fondatori della Home") {
				t.Fatal("missing private notice for Home admin")
			}
		} else if !strings.Contains(body, "Pagina non trovata.") || strings.Contains(body, "eliminato") {
			t.Fatal("local moderator should see the ordinary 404")
		}
	}
}

func TestItalianTelegramFeedback(t *testing.T) {
	s := testStore(t)
	must(t, s.initLanguage(italian))
	a, err := newApp(s, "https://example.test")
	must(t, err)
	a.bot = &telegram{}
	var update telegramUpdate
	msg := &update.Message
	msg.Chat.Type, msg.Chat.ID, msg.From.ID = "private", 123, 123
	msg.Date, msg.Text = time.Now().Unix(), "/recover"
	for i := 1; i <= 8; i++ {
		reply, err := a.telegramReply(update)
		must(t, err)
		text, _ := reply["text"].(string)
		if !strings.Contains(text, "non è collegato") || !strings.Contains(text, a.origin+"/account") ||
			strings.Contains(text, "verranno sospese") != (i == 8) {
			t.Fatalf("incorrect recovery feedback on request %d", i)
		}
	}
}

func TestItalianHomeChat(t *testing.T) {
	s, now, key := moderatorFixture(t)
	must(t, s.initLanguage(italian))
	q := authorRequest(t, s, "alice", now)
	q.room = &chatRoom{pool: testStore(t).primary}
	must(t, q.login("alice", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for path, want := range map[string]string{
		"/chat":                            "Partecipa per 1",
		"/about":                           "Puoi scorrere gli ultimi 1.000 messaggi",
		"/privacy":                         "gli ultimi 1.000 messaggi",
		"/static/chat.js?lang=it":          "Messaggio rimosso",
		"/static/chat-images.js?lang=it":   "Ingrandisci",
		"/static/chat-ban.js?lang=it":      "Proponi sospensione",
		"/static/chat-mentions.js?lang=it": "Vai alla riga",
	} {
		body := getPage(t, q.app, path, 200, cookie).Body.String()
		if !strings.Contains(body, want) || strings.Contains(body, "%!") {
			t.Errorf("%s: check Italian text %q", path, want)
		}
		if path == "/chat" {
			for _, name := range []string{"chat", "chat-mentions", "chat-ban"} {
				if !strings.Contains(body, name+".js?v="+webRelease+"&amp;lang=it") {
					t.Errorf("missing localized %s", name)
				}
			}
		}
	}
}
