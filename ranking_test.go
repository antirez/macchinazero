package main

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestPowerRanking(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	now := time.Now().Unix()
	q := authorRequest(t, s, "writer", now)
	p := page{request: q}
	// Existing installations have the old exponential ranks. The first
	// visit converts these without changing publication times or scores.
	for i, story := range []struct{ hours, score int }{{23, 48}, {13, 13}, {1, 0}, {1, -1}} {
		id := int64(i + 1)
		at := now - int64(story.hours)*3600
		_, err := s.insert(&item{content: content{Title: num(id)}}, "writer", "", "", at)
		must(t, err)
		_, err = s.do("HSET", s.prefix+"i:"+num(id), "score", story.score)
		must(t, err)
		if story.score != 0 {
			_, err = s.do("ZADD", s.prefix+"top", at+int64(story.score)*3600, id)
			must(t, err)
		}
	}
	check := func(want ...int64) {
		t.Helper()
		ids, err := p.topIDs("top", 0)
		must(t, err)
		if !slices.Equal(ids, want) {
			t.Fatalf("got %v, want %v", ids, want)
		}
	}
	rank := func(id int64) float64 {
		t.Helper()
		value, err := redis.Float64(s.do("ZSCORE", s.prefix+"top", id))
		must(t, err)
		return value
	}
	check(2, 1, 3, 4)
	first := rank(1)
	want := float64(now+29*3600) - 28*3600/math.Cbrt(193)
	if math.Abs(first-want) > .001 || rank(3) != float64(now-3600) || rank(4) >= rank(3) {
		t.Fatal("wrong age, vote weight or sign")
	}
	q.Now = now + 29
	check(2, 1, 3, 4)
	if rank(1) != first {
		t.Fatal("rereading Top refreshed too soon")
	}
	q.Now++
	must(t, p.feed("new", 1))
	if rank(1) <= first || p.Items[0].ID != 4 {
		t.Fatal("New must refresh Top and retain publication order")
	}
	q.Now = now + 3600
	check(1, 2, 3, 4)

	// A pending upvote cancels the downvote only after settlement.
	// Returning to zero must restore the timestamp even while the
	// periodic refresh is throttled, since it skips zero-score rows.
	founder(t, s, "voter")
	_, err := s.run(votes, "up", q.Now, "voter", 4)
	must(t, err)
	q.Now += 59
	check(1, 2, 3, 4)
	_, err = s.run(votes, "settle", q.Now+1)
	must(t, err)
	if rank(4) != rank(3) {
		t.Fatal("settlement did not restore publication time")
	}
}

func TestEarlyVotesOnTop(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	now := time.Now().Unix()
	p := page{request: authorRequest(t, s, "writer", now)}
	add := func(age int64, score int) int64 {
		t.Helper()
		it := &item{content: content{Title: "Story"}}
		_, err := s.insert(it, "writer", "", "", now-age)
		must(t, err)
		_, err = s.do("HSET", s.prefix+"i:"+num(it.ID), "score", score)
		must(t, err)
		return it.ID
	}
	// After a quiet night, new stories should be able to earn a place
	// among yesterday's stories without immediately displacing the leaders.
	for range 7 {
		add(18*3600, 3)
	}
	for range 8 {
		add(14*3600, 4)
	}
	for range 10 {
		add(14*3600, 13)
	}
	two, one, zero := add(300, 2), add(240, 1), add(30, 0)
	must(t, p.feed("top", 1))
	if len(p.Items) != feedSize || p.Items[10].ID != two || p.Items[19].ID != one {
		t.Fatal("early votes should earn a place below established leaders")
	}
	for _, it := range p.Items {
		if it.Score <= 0 {
			t.Fatal("a fresh zero displaced a supported story")
		}
	}
	if len(p.Fresh) == 0 || p.Fresh[0].ID != zero {
		t.Fatal("unvoted story lost its Just posted shortcut")
	}
	must(t, p.feed("new", 1))
	if p.Items[0].ID != zero {
		t.Fatal("ranking affected New")
	}
}

func TestRankPromotionRSS(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	now := time.Now().Unix()
	q := authorRequest(t, s, "writer", now)
	p := page{request: q}
	// Put a close contest at the bottom of the front page. The older
	// story catches up solely through aging. Only a feed reader visits.
	for i := 1; i <= feedSize+1; i++ {
		hours, score := 1, 8
		switch i {
		case feedSize:
			hours, score = 13, 13
		case feedSize + 1:
			hours, score = 23, 48
		}
		id := num(int64(i))
		_, err := s.insert(&item{content: content{Title: id}}, "writer", "", "", now-int64(hours)*3600)
		must(t, err)
		_, err = s.do("HSET", s.prefix+"i:"+id, "score", score)
		must(t, err)
	}
	before, err := p.topIDs("top", 0)
	must(t, err)
	if before[feedSize] != feedSize+1 {
		t.Fatal("challenger must begin on page two")
	}
	q.Now += 3600
	for range 2 {
		doc, err := q.buildRSS("/top/rss")
		must(t, err)
		if len(doc.Items) != feedSize+1 || doc.Items[0].Title != num(feedSize+1) ||
			doc.Items[0].Date != time.Unix(now+3600, 0).UTC().Format(time.RFC1123Z) {
			t.Fatal("missing or repeated age-only promotion")
		}
		q.Now += 60
	}
	after, err := p.topIDs("top", 0)
	must(t, err)
	if after[feedSize-1] != feedSize+1 || after[feedSize] != feedSize {
		t.Fatal("front page disagrees with RSS")
	}
}

func TestRankSweep(t *testing.T) {
	s := testStore(t)
	// An older story is outside both the current leaders and the newest
	// batch. A second visit should find it even with a new submission.
	now := time.Now().Unix()
	feed := "top:design"
	for i := 1; i <= 201; i++ {
		for _, key := range []string{feed, "new:design"} {
			_, err := s.do("ZADD", s.prefix+key, i, i)
			must(t, err)
		}
	}
	_, err := s.do("HSET", s.prefix+"i:1", "time", now-3600, "score", 10)
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"top", 17, 1)
	must(t, err)
	// Simulate a stale New entry. Refreshes can only update members.
	_, err = s.do("ZREM", s.prefix+feed, 2)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"i:2", "time", now, "score", 100)
	must(t, err)
	for step, want := range []int{201, 1} {
		_, err := s.run(topStories, feed, "refresh", now+int64(step)*30)
		must(t, err)
		leaders, err := redis.Ints(s.do("ZREVRANGE", s.prefix+feed, 0, 0))
		must(t, err)
		if !slices.Equal(leaders, []int{want}) {
			t.Fatalf("sweep %d got %v, want %d", step, leaders, want)
		}
		_, err = s.do("ZADD", s.prefix+"new:design", 202, 202)
		must(t, err)
	}
	home, err := redis.Int(s.do("ZSCORE", s.prefix+"top", 1))
	must(t, err)
	if home != 17 {
		t.Fatal("community refresh changed Home")
	}
}
