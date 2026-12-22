package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestTelegramRecovery(t *testing.T) {
	db := testStore(t)
	key := founder(t, db, "alice")
	a, err := newApp(db, "https://example.test")
	must(t, err)
	// The test only talks to this loopback stand-in. It has no bot token.
	replies := make(chan string, 10)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sendMessage" {
			t.Errorf("unexpected Telegram endpoint %s", r.URL.Path)
		}
		var message struct {
			Text      string
			Chat      int64 `json:"chat_id"`
			Protected bool  `json:"protect_content"`
			Markup    struct {
				Buttons [][]struct {
					Copy struct{ Text string } `json:"copy_text"`
				} `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil || message.Chat != 123456789 {
			t.Error("unexpected Telegram recipient")
		}
		if message.Protected {
			code, _, _ := strings.Cut(message.Text, "\n")
			buttons := message.Markup.Buttons
			if len(buttons) != 1 || len(buttons[0]) != 1 || buttons[0][0].Copy.Text != code {
				t.Error("missing or incorrect code copy button")
			}
		}
		replies <- message.Text
		fmt.Fprint(w, `{"ok":true,"result":{}}`)
	}))
	defer fake.Close()
	a.bot = &telegram{endpoint: fake.URL + "/", client: *fake.Client()}
	a.bot.name.Store("mz_test_bot")
	now := time.Now().Unix()
	var update telegramUpdate
	update.Message.Chat.ID = 123456789
	update.Message.From.ID = 123456789
	update.Message.Date = now
	deliver := func(text string) {
		t.Helper()
		update.Message.Text = text
		a.telegramBatch(context.Background(), []telegramUpdate{update})
	}
	getCode := func() string {
		t.Helper()
		select {
		case message := <-replies:
			code := regexp.MustCompile(`[A-Za-z0-9_-]{22}|[0-9]{8}`).FindString(message)
			if code == "" {
				t.Fatal("no code in private reply")
			}
			return code
		default:
			t.Fatal("expected a bot reply")
			return ""
		}
	}

	w := httptest.NewRecorder()
	q := &request{app: a, w: w, Now: now, r: httptest.NewRequest("POST", "https://example.test/telegram/confirm", nil)}
	must(t, q.login("alice", key))
	sid := w.Result().Cookies()[0].Value
	must(t, q.telegramAction("/telegram/link", nil))
	match := regexp.MustCompile(`https://t.me/mz_test_bot\?start=([a-zA-Z0-9_-]{43})`).FindStringSubmatch(w.Body.String())
	if len(match) != 2 {
		t.Fatal("private start URL missing")
	}
	start := "/start " + match[1]
	if !strings.Contains(w.Body.String(), start+"</textarea>") || !strings.Contains(w.Body.String(), "Copy command") {
		t.Fatal("missing manual pairing command")
	}
	update.Message.Chat.Type = "group"
	deliver(start)
	update.Message.Chat.Type = "private"
	update.Message.From.Bot = true
	deliver(start)
	if len(replies) != 0 {
		t.Fatal("bot or group used a private invitation")
	}
	update.Message.From.Bot = false
	deliver("/start@another_bot")
	deliver("/recover")
	if len(replies) != 0 {
		t.Fatal("unlinked recovery or command for another bot got a reply")
	}
	deliver("/start")
	select {
	case help := <-replies:
		if !strings.Contains(help, "/account") || !strings.Contains(help, "/recover") || strings.Contains(help, match[1]) {
			t.Fatal("missing instructions or leaked invitation")
		}
	default:
		t.Fatal("bare /start was ignored")
	}
	deliver("/start")
	if len(replies) != 0 {
		t.Fatal("repeated Start bypassed the help limit")
	}
	// The initial Start must neither consume the invitation nor prevent
	// immediate setup using the full command, including pasted whitespace.
	deliver(" " + start + "\n")
	pair := getCode()
	confirm := url.Values{"key": {key}, "code": {pair}}
	other := *q
	other.CSRF = token()
	refused(t, other.telegramAction("/telegram/confirm", confirm))
	must(t, q.telegramAction("/telegram/confirm", confirm))
	refused(t, q.telegramAction("/telegram/confirm", confirm))
	u, err := db.lookup("alice")
	must(t, err)
	if !u.Linked {
		t.Fatal("Telegram was not linked")
	}
	record, err := redis.String(db.do("HGET", db.prefix+"u:alice", "telegram"))
	must(t, err)
	if record == "123456789" {
		t.Fatal("raw chat ID persisted")
	}

	guest := &request{app: a, w: httptest.NewRecorder(), Now: now, CSRF: token(),
		r: httptest.NewRequest("POST", "/recover", nil)}
	reset := func(code string) error {
		return guest.telegramAction("/recover", url.Values{"name": {"alice"}, "code": {code}})
	}
	deliver("/recover@mz_test_bot")
	code := getCode()
	ttl, err := redis.Int(db.do("TTL", db.prefix+"tg:recover:alice"))
	must(t, err)
	if ttl < 295 || ttl > 300 {
		t.Fatal("wrong code lifetime")
	}
	deliver("/recover")
	if len(replies) != 0 {
		t.Fatal("rate limit failed")
	}
	if len(code) != 22 {
		t.Fatal("expected a high-entropy recovery code")
	}
	for i := 0; i < 20; i++ {
		refused(t, reset(token()[:22]))
	}
	must(t, reset(code))
	_, stale := offeredKey(t, guest)
	old, err := db.session(sid)
	must(t, err)
	if old == nil || !old.accepts(key) {
		t.Fatal("preview invalidated the old key")
	}
	clearCooldown := func() {
		_, err := db.do("DEL", db.prefix+"tg:cool:"+record)
		must(t, err)
	}
	clearCooldown()
	deliver("/start recover")
	guest.w = httptest.NewRecorder()
	code = getCode()
	refused(t, guest.post("/recover/confirm", stale))
	must(t, reset(code))
	newKey, saved := offeredKey(t, guest)
	must(t, guest.post("/recover/confirm", saved))
	old, err = db.session(sid)
	must(t, err)
	if old != nil || guest.User.accepts(key) {
		t.Fatal("old session or key survived recovery")
	}
	if newKey == "" || !guest.User.accepts(newKey) {
		t.Fatal("replacement key was not displayed")
	}
	guest.User = nil
	refused(t, reset(code))
	clearCooldown()
	deliver("/recover")
	code = getCode()
	q.User, err = db.lookup("alice")
	must(t, err)
	must(t, q.telegramAction("/telegram/unlink", url.Values{"key": {newKey}}))
	refused(t, reset(code))
	deliver("/recover")
	deliver(start)
	if len(replies) != 0 {
		t.Fatal("bot replied to an unlinked chat or spent invitation")
	}
}

func offeredKey(t *testing.T, q *request) (string, url.Values) {
	t.Helper()
	html := q.w.(*httptest.ResponseRecorder).Body.String()
	key := regexp.MustCompile(`mz_[A-Za-z0-9_-]{43}`).FindString(html)
	form := regexp.MustCompile(`name="confirmation" value="([^"]+)"`).FindStringSubmatch(html)
	if key == "" || len(form) != 2 || strings.Count(html, key) != 1 || strings.Contains(html, "<nav") {
		t.Fatal("expected an isolated key and confirmation")
	}
	q.w = httptest.NewRecorder()
	values := url.Values{"confirmation": {form[1]}, "saved": {"yes"}}
	if strings.Contains(html, "Accept and join") {
		values.Set("accept", "v2")
	}
	return key, values
}

func TestRotateFailure(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "alice")
	q := authorRequest(t, s, "alice", time.Now().Unix())
	q.CSRF = token()
	must(t, q.post("/rotate", url.Values{"key": {key}}))
	replacement, saved := offeredKey(t, q)
	saved.Del("saved")
	refused(t, q.post("/rotate/confirm", saved))
	saved.Set("saved", "yes")
	other := *q
	other.CSRF = token()
	refused(t, other.post("/rotate/confirm", saved))
	refused(t, q.confirmKey("recover", saved))
	current, err := s.lookup("alice")
	must(t, err)
	if !current.accepts(key) {
		t.Fatal("unconfirmed rotation changed the account")
	}

	// Simulate failure after Redis installed the key but before a session
	// can be issued. The saved replacement must still work at /login.
	_, err = s.do("SET", s.prefix+"session-seq", "unavailable")
	must(t, err)
	if err = q.post("/rotate/confirm", saved); err == nil {
		t.Fatal("expected session creation failure")
	}
	_, err = s.do("DEL", s.prefix+"session-seq")
	must(t, err)
	refused(t, q.post("/rotate/confirm", saved))
	refused(t, q.login("alice", key))
	must(t, q.login("alice", replacement))
}

func TestTelegramHelpBudget(t *testing.T) {
	a := &app{store: testStore(t), bot: &telegram{}}
	for i := int64(1); i <= 12; i++ {
		if a.telegramHelp(i, num(i), 100) == nil {
			t.Fatal("missing help")
		}
	}
	if a.telegramHelp(13, "13", 159) != nil || len(a.bot.help) != 12 {
		t.Fatal("help delivery is unbounded")
	}
	if a.telegramHelp(13, "13", 160) == nil || len(a.bot.help) != 1 {
		t.Fatal("expired help budget did not reset")
	}
}

func TestBackupAlertOptIn(t *testing.T) {
	db := testStore(t)
	key := founder(t, db, "operator")
	a, err := newApp(db, "https://example.test")
	must(t, err)
	a.bot = &telegram{operator: "operator"}
	var update telegramUpdate
	update.Message.Chat.Type = "private"
	update.Message.Date = time.Now().Unix()
	command := func(id int64, cmd string, expect bool) {
		t.Helper()
		update.Message.From.ID = id
		update.Message.Chat.ID = id
		update.Message.Text = cmd
		reply, err := a.telegramReply(update)
		must(t, err)
		if (reply != nil) != expect {
			t.Fatal("unexpected subscription reply")
		}
	}
	check := func(want string) {
		t.Helper()
		got, err := redis.String(db.do("GET", db.prefix+"backup:chat:operator"))
		if err != nil && err != redis.ErrNil || got != want {
			t.Fatal("unexpected backup destination")
		}
	}
	command(123, "/backupalerts", false)
	chat := a.sign("telegram-chat", "", "123")
	_, err = db.do("HSET", db.prefix+"u:operator", "telegram", chat)
	must(t, err)
	command(123, "/backupalerts", false)
	_, err = db.do("SET", db.prefix+"tg:owner:"+chat, "operator")
	must(t, err)
	command(456, "/backupalerts", false)
	command(123, "/backupalerts 456", false)
	check("")
	command(123, "/backupalerts", true)
	command(456, "/backupalerts off", false)
	check("123")
	_, err = db.do("HSET", db.prefix+"u:operator", "mod", 0)
	must(t, err)
	command(456, "/backupalerts off", false)
	check("123")
	command(123, "/backupalerts off", true)
	check("")
	command(123, "/backupalerts", false)
	check("")
	_, err = db.do("HSET", db.prefix+"u:operator", "mod", 1)
	must(t, err)
	command(123, "/backupalerts", true)
	command(123, "/backupalerts off", true)
	check("")
	command(123, "/backupalerts", true)
	_, err = db.run(recovery, "unlink", "operator", digest(key))
	must(t, err)
	check("")
}
