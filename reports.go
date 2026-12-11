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
