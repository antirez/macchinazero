package main

import (
	"github.com/gomodule/redigo/redis"
	"slices"
)

type reportReason struct{ Code, Label string }

// Stable codes keep stored counts independent of the wording in the UI.
var reasonCodes = []string{"spam", "scam", "abuse", "hate", "threat", "privacy", "impersonation", "malware", "flood", "offtopic", "other"}

func (p *page) ReportReasons() []reportReason {
	list := make([]reportReason, 0, len(reasonCodes))
	for _, code := range reasonCodes {
		list = append(list, reportReason{code, p.lang.text("reason." + code)})
	}
	return list
}

func validReason(code string) bool { return slices.Contains(reasonCodes, code) }

var reviewScopes = script("review_scopes")

// Only Home moderators need to discover queues outside their own grants.
// Include Home and the selected scope even after their last item is cleared.
func (p *page) founderReviewCounts(c redis.Conn) error {
	p.ReviewCounts = map[string]int{"": 0}
	p.ReviewCounts[p.Sub] = 0
	if !p.ScopedReview && len(p.Items) == p.PendingReviews {
		for _, it := range p.Items {
			p.ReviewCounts[it.Sub]++
		}
		return nil
	}
	// A filtered or paginated view can omit whole communities. Read just
	// the scope of each pending item in bounded batches, without scanning
	// inactive communities or fetching the bodies of other pages.
	const batch = 128
	for start := 0; start < p.PendingReviews; start += batch {
		subs, err := redis.Strings(reviewScopes.Do(c, p.prefix, start, start+batch-1))
		if err != nil {
			return err
		}
		for _, sub := range subs {
			p.ReviewCounts[sub]++
		}
	}
	return nil
}

// Only moderators fetch these counts. No reporter names reach the template.
func (p *page) reportCounts(items []*item) error {
	c := p.primary.Get()
	defer c.Close()
	for _, it := range items {
		if !p.User.CanModerate(it.Sub) {
			return missing()
		}
		if err := c.Send("HGETALL", p.prefix+"reasons:"+num(it.ID)); err != nil {
			return err
		}
	}
	if err := c.Flush(); err != nil {
		return err
	}
	for _, it := range items {
		counts, err := redis.StringMap(c.Receive())
		if err != nil {
			return err
		}
		for _, reason := range reasonCodes {
			if count := counts[reason]; count != "" {
				it.ReportCounts = append(it.ReportCounts, p.lang.text("reason."+reason)+" × "+count)
			}
		}
	}
	return nil
}
