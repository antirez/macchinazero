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
	help     map[string]int64 // Private chat digests, owned by the poll loop.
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

// A plain Start has no account binding. Offer instructions only, at most
// once per chat and twelve times in total in a rolling minute. The map is
// bounded and independent of the code delivery and verification budgets.
func (a *app) telegramHelp(id int64, chat string, now int64) map[string]any {
	b := a.bot
	if b.help == nil {
		b.help = make(map[string]int64)
	}
	for key, sent := range b.help {
		if now-sent >= 60 {
			delete(b.help, key)
		}
	}
	if _, seen := b.help[chat]; seen || len(b.help) >= 12 {
		return nil
	}
	b.help[chat] = now
	text := "To link Telegram, open " + a.origin + "/account in your browser. Choose Set up Telegram recovery → Link Telegram. " +
		"Copy the full command from the page and send it here. Return to the same tab to confirm.\n\n" +
		"Already linked and lost your key? Send /recover and enter the code at " + a.origin + "/recover.\n\n" +
		"Never send your access key in this chat."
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
	if len(fields) == 0 || len(fields) > 2 {
		return nil, nil
	}
	command, bot, addressed := strings.Cut(fields[0], "@")
	if addressed && !strings.EqualFold(bot, a.BotName()) {
		return nil, nil
	}
	arg := ""
	if len(fields) == 2 {
		arg = fields[1]
	}
	chat := a.sign("telegram-chat", "", num(msg.Chat.ID))
	var op, secret string
	switch {
	case command == "/start" && arg == "":
		return a.telegramHelp(msg.Chat.ID, chat, now), nil
	case command == "/backupalerts" && a.bot.operator != "" && (arg == "" || arg == "off"):
		// Delivery needs a real chat ID. Only the configured operator can
		// opt in, from their previously verified private recovery chat.
		id := num(msg.Chat.ID)
		text := "Backup alerts enabled. This saves your chat ID for delivery. Send /backupalerts off to stop."
		if arg == "off" {
			id = ""
			text = "Backup alerts disabled."
		}
		result, err := a.run(recovery, "alerts", a.bot.operator, chat, id)
		if err != nil || result != "ok" {
			return nil, err
		}
		return map[string]any{"chat_id": msg.Chat.ID, "text": text}, nil
	case command == "/start" && invitation.MatchString(arg):
		op, secret = "pair", digest(arg)
	case command == "/recover" && arg == "", command == "/start" && arg == "recover":
		op = "recover"
	default:
		return nil, nil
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
			return nil, err
		}
		code = fmt.Sprintf("%08d", n.Int64())
	}
	result, err := a.run(recovery, op, chat, a.sign("telegram-code", op, code), secret)
	if err != nil {
		return nil, err
	}
	if result != "sent" {
		return nil, nil
	}
	instructions := "Enter this code at " + a.origin + "/recover with your Macchina Zero username to replace your access key."
	if op == "pair" {
		instructions = "Return to the original browser tab and enter this code to link Telegram."
	}
	text := code + "\n\n" + instructions + "\n\nExpires in five minutes. Never share this code or send your access key in chat."
	button := map[string]any{"text": "Copy code", "copy_text": map[string]string{"text": code}}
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
		return q.render(200, &page{request: q, View: "link", Title: "Link Telegram", Secret: nonce})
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
