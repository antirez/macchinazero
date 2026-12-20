package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
)

const (
	ledgerLimit       = 1000
	ledgerPageSize    = 50
	dailyEarningLimit = 100
)

var (
	ledgerUpgrade   = script("ledger_upgrade")
	earningsUpgrade = calendarScript("earnings_upgrade", 0)
	ledgerPage      = script("ledger_page")
	spentUpgrade    = script("spent_upgrade", "ledger")
)

func (q *request) EarnedToday() int64 {
	if q.User != nil && q.User.earnedDay == civilDay(time.Unix(q.Now, 0).In(q.siteLocation()))+q.dayShift {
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
		if len(f) != 6 || englishText["transaction."+f[4]] == "" {
			return fmt.Errorf("invalid ledger entry")
		}
		t := transaction{Time: number(f[1]), Amount: number(f[2]), Balance: number(f[3]), Reason: p.lang.text("transaction." + f[4])}
		ref := f[5]
		t.DayOnly = f[4] == "anonymous" || ref == "[anonymous]"
		switch {
		case f[4] == "pass" && p.Now <= t.Time/86400*86400+30*86400:
			// Only past buyers need the old redemption page.
			t.Label, t.Link = p.lang.text("ledger.use_pass"), "/anonymous"
		case ref == "":
		case ref == "[anonymous]":
			t.Label = p.lang.text("ledger.anonymous")
		case ref == "[deleted]":
			t.Label = p.lang.text("ledger.deleted")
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
		t.Label = p.lang.text("ledger.comment", it.ID)
		if it.Story() {
			t.Label = p.lang.text("ledger.story", it.ID)
		}
		if it.Status == "live" {
			t.Link = it.Link()
		}
	}
	return nil
}
