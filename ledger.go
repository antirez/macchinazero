package main

import (
	"fmt"
	"strings"

	"github.com/gomodule/redigo/redis"
)

const ledgerLimit = 100

type transaction struct {
	Time, Amount, Balance int64
	Reason, Label, Link   string
}

var transactionNames = map[string]string{
	"founder": "Founder grant", "welcome": "Welcome gift", "mined": "Mined by reading",
	"story": "Submitted", "comment": "Posted", "pass": "Anonymous pass",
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
	rows, err := redis.Strings(p.do("ZREVRANGE", p.prefix+"ledger:"+p.User.Name, 0, limit-1))
	if err != nil {
		return err
	}
	var ids []int64
	var indexes []int
	for _, raw := range rows {
		// Sequence, timestamp, signed change, available balance, reason, reference.
		f := strings.Split(raw, ":")
		if len(f) != 6 || transactionNames[f[4]] == "" {
			return fmt.Errorf("invalid ledger entry")
		}
		t := transaction{Time: number(f[1]), Amount: number(f[2]), Balance: number(f[3]), Reason: transactionNames[f[4]]}
		ref := f[5]
		switch {
		case ref == "":
		case ref == "[deleted]":
			t.Label = ref
		case f[4] == "sent" || f[4] == "received":
			t.Label, t.Link = ref, "/u/"+ref
		default:
			// A numeric community name is indistinguishable from an
			// item ID without the transaction type.
			switch f[4] {
			case "propose", "back", "expired", "cancelled", "withdrawn", "opened":
				t.Label, t.Link = "#"+ref, "/s/"+ref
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
