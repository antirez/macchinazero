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
	update.Message.Date = now - 301
	deliver(start)
	update.Message.Date = now
	update.Message.From.ID++
	deliver("/recover")
	update.Message.From.ID--
	if len(replies) != 0 {
		t.Fatal("bot answered a stale, misaddressed or mismatched message")
	}
	feedback := func(cmd, want string) string {
		t.Helper()
		deliver(cmd)
		select {
		case text := <-replies:
			if !strings.Contains(text, want) || strings.Contains(text, match[1]) || strings.Contains(text, "alice") || strings.Contains(text, key) {
				t.Fatal("incorrect feedback or leaked private information")
			}
			return text
		default:
			t.Fatal("missing feedback")
			return ""
		}
	}
	html := getPage(t, a, "/recover", 200, nil).Body.String()
	_, tail, ok := strings.Cut(html, "https://t.me/mz_test_bot?start=")
	payload, _, _ := strings.Cut(tail, "\"")
	if !ok || payload != "recover" {
		t.Fatal("wrong recovery link")
	}
	deepLink := "/start " + payload
	feedback("/recover", "not linked")
	feedback(deepLink, "not linked")
	feedback("/start", "/account")
	feedback(start+" extra", "Invalid setup")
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
	feedback(start, "already linked")
	deliver("/recover@mz_test_bot")
	code := getCode()
	ttl, err := redis.Int(db.do("TTL", db.prefix+"tg:recover:alice"))
	must(t, err)
	if ttl < 295 || ttl > 300 {
		t.Fatal("wrong code lifetime")
	}
	feedback("/recover", "send /recover again in ")
	_, err = db.do("EXPIRE", db.prefix+"tg:cool:"+record, 12)
	must(t, err)
	if !regexp.MustCompile("again in 1[0-3]s").MatchString(feedback(deepLink, "latest code")) {
		t.Fatal("repeat request did not report the remaining cooldown")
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
	deliver(deepLink)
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
	// Simulate a later request after the informational reply window.
	a.bot.notices = nil
	feedback("/recover", "not linked")
	feedback(start, "expired or already used")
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

func TestTelegramFeedback(t *testing.T) {
	db := testStore(t)
	a, err := newApp(db, "https://example.test")
	must(t, err)
	a.bot = &telegram{}
	a.bot.name.Store("mz_test_bot")
	var update telegramUpdate
	msg := &update.Message
	msg.Chat.Type, msg.Chat.ID, msg.From.ID = "private", 123, 123
	msg.Date = time.Now().Unix()
	for _, tc := range []struct{ cmd, want string }{
		{"/help@MZ_TEST_BOT", "/account"},
		{"/oops", "/start"},
		{"hello secret@example.com", "/recover"},
		{"/start secret", "Invalid setup"},
		{"/start recover secret", "Invalid setup"},
		{"/recover secret", "by itself"},
		{"/recover secret extra", "by itself"},
		{"/backupalerts", "unavailable"},
	} {
		msg.Text = tc.cmd
		reply, err := a.telegramReply(update)
		must(t, err)
		text, _ := reply["text"].(string)
		if !strings.Contains(text, tc.want) || strings.Contains(text, "secret") || reply["chat_id"] != msg.Chat.ID || reply["reply_markup"] != nil {
			t.Errorf("unexpected reply to %q", tc.cmd)
		}
	}
	msg.Text = "/help"
	if reply, err := a.telegramReply(update); reply != nil || err != nil {
		t.Fatal("missing per-chat flood limit")
	}
	// The same chat must still be able to receive a legitimate code.
	founder(t, db, "alice")
	chat := a.sign("telegram-chat", "", "123")
	_, err = db.do("SET", db.prefix+"tg:owner:"+chat, "alice")
	must(t, err)
	_, err = db.do("HSET", db.prefix+"u:alice", "telegram", chat)
	must(t, err)
	msg.Text = "/recover"
	reply, err := a.telegramReply(update)
	must(t, err)
	if reply["protect_content"] != true || reply["reply_markup"] == nil {
		t.Fatal("feedback limit blocked code delivery")
	}
}

func TestTelegramFeedbackOnError(t *testing.T) {
	db := testStore(t)
	a, err := newApp(db, "https://example.test")
	must(t, err)
	a.bot = &telegram{}
	var update telegramUpdate
	msg := &update.Message
	msg.Chat.Type, msg.Chat.ID, msg.From.ID = "private", 123, 123
	msg.Date, msg.Text = time.Now().Unix(), "/recover"
	// Force a Redis type error when looking up the chat.
	chat := a.sign("telegram-chat", "", "123")
	_, err = db.do("LPUSH", db.prefix+"tg:owner:"+chat, "invalid")
	must(t, err)
	reply, err := a.telegramReply(update)
	text, _ := reply["text"].(string)
	if err == nil || !strings.Contains(text, "try again") || strings.Contains(text, "WRONGTYPE") || strings.Contains(text, chat) {
		t.Fatal("processing error should give a safe retry message")
	}
}

func TestTelegramFeedbackBudget(t *testing.T) {
	b := &telegram{}
	for i := int64(1); i <= 60; i++ {
		if b.notice(i, num(i), 100, english, "help") == nil {
			t.Fatal("missing help")
		}
	}
	if b.notice(61, "61", 159, english, "help") != nil || len(b.notices) != 60 {
		t.Fatal("feedback delivery is unbounded")
	}
	if b.notice(61, "61", 160, english, "help") == nil || len(b.notices) != 1 {
		t.Fatal("expired feedback budget did not reset")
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
	command := func(id int64, cmd, want string) {
		t.Helper()
		update.Message.From.ID = id
		update.Message.Chat.ID = id
		update.Message.Text = cmd
		reply, err := a.telegramReply(update)
		must(t, err)
		text, _ := reply["text"].(string)
		if !strings.Contains(text, want) || strings.Contains(text, "operator") {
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
	command(123, "/backupalerts", "unavailable")
	chat := a.sign("telegram-chat", "", "123")
	_, err = db.do("HSET", db.prefix+"u:operator", "telegram", chat)
	must(t, err)
	command(123, "/backupalerts", "unavailable")
	_, err = db.do("SET", db.prefix+"tg:owner:"+chat, "operator")
	must(t, err)
	command(456, "/backupalerts", "unavailable")
	command(123, "/backupalerts 456", "Send /backupalerts")
	command(123, "/backupalerts off extra", "Send /backupalerts")
	check("")
	command(123, "/backupalerts", "enabled")
	command(456, "/backupalerts off", "unavailable")
	check("123")
	_, err = db.do("HSET", db.prefix+"u:operator", "mod", 0)
	must(t, err)
	command(456, "/backupalerts off", "unavailable")
	check("123")
	command(123, "/backupalerts off", "disabled")
	check("")
	command(123, "/backupalerts", "unavailable")
	check("")
	_, err = db.do("HSET", db.prefix+"u:operator", "mod", 1)
	must(t, err)
	command(123, "/backupalerts", "enabled")
	command(123, "/backupalerts off", "disabled")
	check("")
	command(123, "/backupalerts", "enabled")
	_, err = db.run(recovery, "unlink", "operator", digest(key))
	must(t, err)
	check("")
}
