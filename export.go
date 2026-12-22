package main

import (
	"encoding/json"
	"net/url"

	"github.com/gomodule/redigo/redis"
)

type accountStats struct{ Saved, Following, SubscribedStories int64 }

func (p *page) accountCounts() error {
	for _, v := range []struct {
		cmd, key string
		dst      *int64
	}{
		{"ZCARD", "saved:", &p.Counts.Saved},
		{"SCARD", "following:", &p.Counts.Following},
		{"ZCARD", "subscriptions:", &p.Counts.SubscribedStories},
	} {
		n, err := redis.Int64(p.do(v.cmd, p.prefix+v.key+p.viewer()))
		if err != nil {
			return err
		}
		*v.dst = n
	}
	return nil
}

// Export an explicit allowlist. In particular, never serialize a Redis
// account hash, another member's text, login secrets or recovery digests.
type accountExport struct {
	Passkeys                                               []passkeyInfo `json:",omitempty"`
	EarlierCommentsV1                                      string
	CommentChoiceAt                                        int64
	Name, Bio, Website, Avatar                             string
	Created, Balance, Held, ReadingSeconds, NextMiningTime int64
	Spent, EarnedToday                                     int64
	SpentPartial                                           bool
	TelegramLinked, Moderator, Founder                     bool
	StoryTitles                                            string
	NewTab                                                 bool
	Following, MutedInChat                                 []string
	Moderates, Founds                                      []string
	Bookmarks, UnreadReplies, Mentions, SubscribedStories  []int64
	Streetcred                                             []transaction
}

type exportedPost struct {
	ID, Root, Parent, Time int64
	Community              string
	Title, URL, Text       string
}

func (q *request) exportAccount(f url.Values) error {
	u := q.User
	if err := q.requireCredential("/account/export", f); err != nil {
		return err
	}
	key := q.prefix + "u:" + u.Name
	fields, err := redis.StringMap(q.do("HGETALL", key))
	if err != nil {
		return err
	}
	if fields["key"] != u.keyHash {
		return bad("Sign in again.")
	}
	p := &page{request: q}
	if err = p.subscriptions(); err != nil {
		return err
	}
	if err = p.loadTransactions(ledgerLimit); err != nil {
		return err
	}
	data := accountExport{EarlierCommentsV1: fields["comment_choice_v1"], CommentChoiceAt: number(fields["comment_choice_at"]),
		Name: u.Name, Bio: u.Bio, Website: u.Website, Avatar: u.Avatar,
		Created: u.Created, Balance: u.Balance, Held: u.Held, ReadingSeconds: number(fields["reading"]), NextMiningTime: number(fields["next"]),
		Spent: u.Spent, SpentPartial: u.SpentPartial, EarnedToday: q.EarnedToday(),
		TelegramLinked: u.Linked, Moderator: u.Reviewer(), Moderates: u.Moderates, Founds: u.Founds, Founder: u.Founder,
		StoryTitles: u.Headline, NewTab: u.NewTab, Following: p.Followed, Streetcred: p.Transactions}
	if u.HasPasskeys {
		keys, err := q.loadPasskeys(u)
		if err != nil {
			return err
		}
		for _, k := range keys.records {
			data.Passkeys = append(data.Passkeys, k.passkeyInfo)
		}
	}
	if data.StoryTitles == "" {
		data.StoryTitles = "external"
	}
	data.MutedInChat, err = redis.Strings(q.do("SMEMBERS", q.prefix+"chat-muted:"+u.Name))
	if err != nil {
		return err
	}
	data.Bookmarks, err = redis.Int64s(q.do("ZREVRANGE", q.prefix+"saved:"+u.Name, 0, 999))
	if err != nil {
		return err
	}
	data.SubscribedStories, err = redis.Int64s(q.do("ZREVRANGE", q.prefix+"subscriptions:"+u.Name, 0, -1))
	if err != nil {
		return err
	}
	data.Mentions, err = redis.Int64s(q.do("ZREVRANGE", q.prefix+"mentions:"+u.Name, 0, -1))
	if err != nil {
		return err
	}
	data.UnreadReplies, err = redis.Int64s(q.do("ZREVRANGE", q.prefix+"alerts:"+u.Name, 0, -1))
	if err != nil {
		return err
	}

	// Use a cursor and a streaming encoder. A failed transfer must be
	// recognizably incomplete, never a plausible partial JSON document.
	h := q.w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Content-Disposition", `attachment; filename="macchinazero.json"`)
	enc := json.NewEncoder(q.w)
	if _, err = q.w.Write([]byte(`{"account":`)); err != nil {
		return err
	}
	if err = enc.Encode(data); err != nil {
		return err
	}
	if _, err = q.w.Write([]byte(`,"posts":[`)); err != nil {
		return err
	}
	before := "+inf"
	first := true
	for {
		ids, err := redis.Int64s(q.do("ZREVRANGEBYSCORE", q.prefix+"by:"+u.Name, before, "-inf", "LIMIT", 0, 64))
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		items, err := q.items(ids, "")
		if err != nil {
			return err
		}
		for _, it := range items {
			before = "(" + num(it.Seq)
			if it.Status != "live" || it.Author != u.Name {
				continue
			}
			if err := q.loadArticle(it); err != nil {
				return err
			}
			if !first {
				if _, err = q.w.Write([]byte(",")); err != nil {
					return err
				}
			}
			first = false
			if err = enc.Encode(exportedPost{it.ID, it.Root, it.Parent, it.Time, it.Sub, it.Title, it.URL, it.Text}); err != nil {
				return err
			}
		}
	}
	if _, err = q.w.Write([]byte(`],"moderation":[`)); err != nil {
		return err
	}
	first = true
	for start := 0; ; start += feedSize {
		raw, err := q.run(cards, "mine", q.Now, u.Name, "", u.Name, start, feedSize)
		if err != nil {
			return err
		}
		var page cardPage
		if err = json.Unmarshal([]byte(raw), &page); err != nil {
			return err
		}
		for _, c := range page.Rows {
			if !first {
				if _, err = q.w.Write([]byte(",")); err != nil {
					return err
				}
			}
			first = false
			if err = enc.Encode(struct {
				ID, Time, Item, Expires, Revoked, Submitted, Reviewed         int64
				Scope, Action, Reason, Explanation, Appeal, Outcome, Response string
			}{c.ID, c.Time, c.Item, c.Expires, c.Revoked, c.Submitted, c.Reviewed, communityLabel(c.Sub), english.cardLabel(c.Kind), english.cardReason(c.Reason), c.Note, c.Appeal, c.Outcome, c.Reply}); err != nil {
				return err
			}
		}
		if !page.More {
			break
		}
	}
	_, err = q.w.Write([]byte("]}\n"))
	return err
}
