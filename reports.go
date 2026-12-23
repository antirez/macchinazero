package main

import "github.com/gomodule/redigo/redis"

type reportReason struct{ Code, Label string }

// Stable codes keep stored counts independent of the wording in the UI.
var reasons = []reportReason{
	{"spam", "Spam or advertising"},
	{"scam", "Scam or phishing"},
	{"abuse", "Harassment or personal attacks"},
	{"hate", "Hate speech"},
	{"threat", "Threats or incitement to violence"},
	{"privacy", "Sharing private information"},
	{"impersonation", "Impersonation"},
	{"malware", "Malicious links or files"},
	{"flood", "Flooding or repeated posts"},
	{"offtopic", "Off-topic disruption"},
	{"other", "Other"},
}

func (p *page) ReportReasons() []reportReason { return reasons }

func validReason(code string) bool {
	for _, reason := range reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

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
		for _, reason := range reasons {
			if count := counts[reason.Code]; count != "" {
				it.ReportCounts = append(it.ReportCounts, reason.Label+" × "+count)
			}
		}
	}
	return nil
}
