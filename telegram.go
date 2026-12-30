package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	recovery   = script("recovery", "authority", "revoke")
	botName    = regexp.MustCompile(`^[a-zA-Z0-9_]{5,32}$`)
	invitation = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

// Long polling keeps the bot token off public HTTP endpoints. Only one
// process should poll a given bot. Failure here must not take down the site.
type telegram struct {
	endpoint string
	client   http.Client
	name     atomic.Value
	notices  []telegramNotice // Private chat digests, owned by the poll loop.
	operator string           // Optional account allowed to subscribe to backup alerts.
}

func (a *app) BotName() string {
	if a.bot == nil {
		return ""
	}
	name, _ := a.bot.name.Load().(string)
	return name
}

func newTelegram(token string) *telegram {
	return &telegram{endpoint: "https://api.telegram.org/bot" + token + "/",
		client: http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

func (b *telegram) call(ctx context.Context, method string, params any, dest any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", b.endpoint+method, bytes.NewReader(data))
	if err != nil {
		return errors.New("invalid Telegram configuration")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	// net/http errors can contain the entire request URL, including the key.
	if err != nil {
		return errors.New("Telegram request failed")
	}
	defer resp.Body.Close()
	var reply struct {
		OK     bool
		Result json.RawMessage
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&reply) != nil || !reply.OK {
		return errors.New("Telegram rejected the request")
	}
	if dest != nil {
		return json.Unmarshal(reply.Result, dest)
	}
	return nil
}

type telegramUpdate struct {
	ID      int64 `json:"update_id"`
	Message struct {
		Text string
		Date int64
		Chat struct {
			ID   int64
			Type string
		}
		From struct {
			ID  int64
			Bot bool `json:"is_bot"`
		}
	}
}

func (a *app) pollTelegram(ctx context.Context) {
	var offset int64
	for ctx.Err() == nil {
		var err error
		if a.BotName() == "" {
			var me struct{ Username string }
			err = a.bot.call(ctx, "getMe", struct{}{}, &me)
			if err == nil && botName.MatchString(me.Username) {
				a.bot.name.Store(me.Username)
			} else {
				err = errors.New("cannot identify bot")
			}
		}
		if err == nil {
			var updates []telegramUpdate
			err = a.bot.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "limit": 20, "allowed_updates": []string{"message"}}, &updates)
			if err == nil && len(updates) > 0 {
				a.telegramBatch(ctx, updates)
				offset = updates[len(updates)-1].ID + 1
			}
		}
		if err != nil && ctx.Err() == nil {
			log.Print("Telegram poll failed. Retrying in 15 seconds.")
			select {
			case <-ctx.Done():
				return
			case <-time.After(15 * time.Second):
			}
		}
	}
}

// Validate in update order. Only accepted requests take a delivery slot.
// Finish the bounded batch before advancing the poll offset.
func (a *app) telegramBatch(ctx context.Context, updates []telegramUpdate) {
	var sends sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, update := range updates {
		if ctx.Err() != nil {
			break
		}
		reply, err := a.telegramReply(update)
		if err != nil {
			log.Print("Telegram message could not be processed")
		}
		if reply == nil {
			continue
		}
		slots <- struct{}{}
		sends.Go(func() {
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := a.bot.call(ctx, "sendMessage", reply, nil); err != nil {
				log.Print("Telegram message could not be delivered")
			}
		})
	}
	sends.Wait()
}

// Allow follow-up questions while bounding replies to unsolicited input.
// Only informational messages count. Never suppress a code or confirmation.
type telegramNotice struct {
	chat string
	sent int64
}

func (b *telegram) notice(id int64, chat string, now int64, lang locale, text string) map[string]any {
	const perChat, total = 8, 60
	for len(b.notices) > 0 && now-b.notices[0].sent >= 60 {
		b.notices = b.notices[1:]
	}
	if len(b.notices) >= total {
		return nil
	}
	count := 0
	for _, n := range b.notices {
		if n.chat == chat {
			count++
		}
	}
	if count >= perChat {
		return nil
	}
	if count == perChat-1 {
		text += "\n\n" + lang.text("telegram.pause")
	}
	b.notices = append(b.notices, telegramNotice{chat, now})
	return map[string]any{"chat_id": id, "text": text}
}

func (a *app) telegramReply(update telegramUpdate) (map[string]any, error) {
	msg := update.Message
	now := time.Now().Unix()
	age := now - msg.Date
	if msg.Chat.Type != "private" || msg.From.Bot || msg.From.ID <= 0 || msg.From.ID != msg.Chat.ID || age > 300 || age < -30 {
		return nil, nil
	}
	fields := strings.Fields(msg.Text)
	if len(fields) == 0 {
		return nil, nil
	}
	command, bot, addressed := strings.Cut(fields[0], "@")
	if strings.HasPrefix(command, "/") && addressed && !strings.EqualFold(bot, a.BotName()) {
		return nil, nil
	}
	chat := a.sign("telegram-chat", "", num(msg.Chat.ID))
	lang, err := a.siteLanguage()
	notice := func(key string, args ...any) map[string]any {
		return a.bot.notice(msg.Chat.ID, chat, now, lang, lang.text(key, args...))
	}
	if err != nil {
		return notice("telegram.failed"), err
	}
	command = strings.ToLower(command)
	arg := strings.Join(fields[1:], " ")
	var op, secret string
	switch {
	case (command == "/start" || command == "/help") && arg == "":
		return notice("telegram.help", a.origin, a.origin), nil
	case command == "/recover" && arg == "", command == "/start" && arg == "recover":
		op = "recover"
	case command == "/start" && invitation.MatchString(arg):
		op, secret = "pair", digest(arg)
	case command == "/recover":
		return notice("telegram.recover_only"), nil
	case command == "/start":
		return notice("telegram.invalid_setup", a.origin), nil
	case command == "/backupalerts":
		if arg != "" && arg != "off" {
			return notice("telegram.backup_help"), nil
		}
		if a.bot.operator == "" {
			return notice("telegram.denied"), nil
		}
		// Delivery needs a real chat ID. Only the configured operator can
		// opt in, from their previously verified private recovery chat.
		id := num(msg.Chat.ID)
		text := "telegram.enabled"
		if arg == "off" {
			id = ""
			text = "telegram.disabled"
		}
		result, err := a.run(recovery, "alerts", a.bot.operator, chat, id)
		if err != nil {
			return notice("telegram.failed"), err
		}
		if result != "ok" {
			return notice("telegram.denied"), nil
		}
		return map[string]any{"chat_id": msg.Chat.ID, "text": lang.text(text)}, nil
	default:
		return notice("telegram.unknown"), nil
	}
	// A reset is public, so use a copyable 132-bit secret. There is no
	// username-wide attempt counter an attacker could exhaust. Pairing
	// already requires the original session and the current access key.
	var code string
	if op == "recover" {
		code = token()[:22]
	} else {
		n, err := rand.Int(rand.Reader, big.NewInt(100000000))
		if err != nil {
			return notice("telegram.failed"), err
		}
		code = fmt.Sprintf("%08d", n.Int64())
	}
	result, err := a.run(recovery, op, chat, a.sign("telegram-code", op, code), secret)
	if err != nil {
		return notice("telegram.failed"), err
	}
	switch result {
	case "sent":
		// Send the code below, independently of the notice budget.
	case "linked":
		return notice("telegram.linked"), nil
	case "invalid":
		if op == "recover" {
			return notice("telegram.unlinked", a.origin), nil
		}
		return notice("telegram.invalid_link", a.origin), nil
	default:
		if seconds, ok := strings.CutPrefix(result, "wait:"); ok {
			return notice("telegram.wait", a.origin, seconds), nil
		}
		return notice("telegram.failed"), errors.New("unexpected Telegram recovery result")
	}
	instructions := lang.text("telegram.recover", a.origin)
	if op == "pair" {
		instructions = lang.text("telegram.pair")
	}
	text := code + "\n\n" + instructions + "\n\n" + lang.text("telegram.expiry")
	button := map[string]any{"text": lang.text("telegram.copy"), "copy_text": map[string]string{"text": code}}
	return map[string]any{
		"chat_id": msg.Chat.ID, "text": text, "protect_content": true,
		"reply_markup": map[string]any{"inline_keyboard": [][]any{{button}}},
	}, nil
}

func (q *request) telegramAction(path string, f url.Values) error {
	name := q.viewer()
	if path == "/telegram/unlink" && name != "" {
		if !q.User.accepts(strings.TrimSpace(f.Get("key"))) {
			return bad("Incorrect access key.")
		}
		if _, err := q.run(recovery, "unlink", name, q.User.keyHash); err != nil {
			return err
		}
		return q.redirect("/account")
	}
	if q.BotName() == "" {
		return missing()
	}
	code := strings.TrimSpace(f.Get("code"))
	if path == "/recover" && name == "" {
		user := strings.ToLower(strings.TrimSpace(f.Get("name")))
		if !username.MatchString(user) || len(code) != 22 {
			return bad("Invalid username or code.")
		}
		proof := q.sign("telegram-code", "recover", code)
		if _, err := q.run(recovery, "verify", user, proof); err != nil {
			return err
		}
		key := "mz_" + q.sign("recover-key", q.CSRF, user+"."+proof)
		return q.offerKey("recover", user, key, proof)
	}
	if name == "" {
		return missing()
	}
	binding := digest(q.CSRF)
	switch path {
	case "/telegram/link":
		nonce := token()
		if _, err := q.run(recovery, "begin", name, digest(nonce), "", binding); err != nil {
			return err
		}
		return q.render(200, &page{request: q, View: "link", Title: q.lang.text("title.link_telegram"), Secret: nonce})
	case "/telegram/confirm":
		if !q.User.accepts(strings.TrimSpace(f.Get("key"))) {
			return bad("Incorrect access key.")
		}
		if _, err := q.run(recovery, "confirm", name, q.sign("telegram-code", "pair", code), q.User.keyHash, binding); err != nil {
			return err
		}
		return q.redirect("/account")
	}
	return missing()
}
