package main

import (
	"fmt"
	"strings"

	"github.com/gomodule/redigo/redis"
)

const (
	ledgerLimit       = 1000
	ledgerPageSize    = 50
	dailyEarningLimit = 100
)

var (
	ledgerUpgrade   = script("ledger_upgrade")
	earningsUpgrade = script("earnings_upgrade")
	ledgerPage      = script("ledger_page")
	spentUpgrade    = script("spent_upgrade", "ledger")
)

func (q *request) EarnedToday() int64 {
	if q.User != nil && q.User.earnedDay == q.Now/86400 {
		return q.User.earned
	}
	return 0
}

func (q *request) DailyLimitReached() bool { return q.EarnedToday() >= dailyEarningLimit }

type transaction struct {
	Time, Amount, Balance int64
	Reason, Label, Link   string
	DayOnly               bool
}

var transactionNames = map[string]string{
	"chat-pass": "Home chat · 8 hours",
	"chat-vote": "Home chat ban vote",
	"chat-long": "Long Home chat message",
	"miniere":   "Miniere entry", "miniere-prize": "Miniere winnings",
	"founder": "Founder grant", "welcome": "Welcome gift", "mined": "Mined by reading",
	"story": "Submitted", "extension": "Extended", "comment": "Posted",
	"anonymous": "Posted anonymously", "pass": "Anonymous pass",
	"up": "Upvoted", "down": "Downvoted", "reward": "Upvote received on",
	"refund": "Refund for", "undo": "Undid vote on", "report": "Reported",
	"sent": "Sent (fee included) to", "received": "Received from",
	"propose": "Held for proposal", "back": "Held for backing",
	"expired": "Proposal expired", "cancelled": "Proposal cancelled", "withdrawn": "Backing withdrawn",
	"opened": "Community opened · hold spent",
}

// Read only the signed-in member's ledger. Resolve item references against
// current metadata so merged comments move and removed content loses its link.
func (p *page) loadTransactions(limit int) error {
	rows, err := redis.Strings(p.do("LRANGE", p.prefix+"transactions:"+p.User.Name, 0, limit-1))
	if err != nil {
		return err
	}
	return p.decodeTransactions(rows)
}

func (p *page) transactionPage(first int64) error {
	c := p.primary.Get()
	values, err := redis.Values(ledgerPage.Do(c, p.prefix, p.User.Name, first, ledgerPageSize))
	c.Close()
	if err != nil {
		return err
	}
	var offset int64
	var rows []string
	if _, err = redis.Scan(values, &offset, &rows); err != nil {
		return err
	}
	if offset > 0 {
		p.Prev = p.Path
		if offset > ledgerPageSize && len(rows) > 0 {
			p.Prev += "?from=" + num(first+ledgerPageSize)
		}
	}
	if len(rows) > ledgerPageSize {
		seq, _, _ := strings.Cut(rows[ledgerPageSize], ":")
		p.Next = p.Path + "?from=" + seq
		rows = rows[:ledgerPageSize]
	}
	return p.decodeTransactions(rows)
}

func (p *page) decodeTransactions(rows []string) error {
	var ids []int64
	var indexes []int
	for _, raw := range rows {
		// Sequence, timestamp, signed change, available balance, reason, reference.
		f := strings.Split(raw, ":")
		if len(f) != 6 || transactionNames[f[4]] == "" {
			return fmt.Errorf("invalid ledger entry")
		}
		t := transaction{Time: number(f[1]), Amount: number(f[2]), Balance: number(f[3]), Reason: transactionNames[f[4]]}
		t.DayOnly = f[4] == "anonymous" || f[5] == "[anonymous]"
		ref := f[5]
		switch {
		case f[4] == "pass" && p.Now <= t.Time/86400*86400+30*86400:
			// Only past buyers need the old redemption page.
			t.Label, t.Link = "Use an existing pass", "/anonymous"
		case ref == "":
		case ref == "[deleted]" || ref == "[anonymous]":
			t.Label = ref
		case f[4] == "sent" || f[4] == "received":
			t.Label, t.Link = ref, "/u/"+ref
		default:
			// A numeric community name is indistinguishable from an
			// item ID without the transaction type.
			switch f[4] {
			case "propose", "back", "expired", "cancelled", "withdrawn", "opened":
				t.Label, t.Link = communityLabel(ref), "/s/"+ref
			default:
				ids = append(ids, number(ref))
				indexes = append(indexes, len(p.Transactions))
			}
		}
		p.Transactions = append(p.Transactions, t)
	}
	if len(ids) == 0 {
		return nil
	}
	items, err := p.metadata(ids, "")
	if err != nil {
		return err
	}
	if err = p.checkContext(items); err != nil {
		return err
	}
	for i, it := range items {
		t := &p.Transactions[indexes[i]]
		t.Label = "comment #" + num(it.ID)
		if it.Story() {
			t.Label = "story #" + num(it.ID)
		}
		if it.Status == "live" {
			t.Link = it.Link()
		}
	}
	return nil
}
