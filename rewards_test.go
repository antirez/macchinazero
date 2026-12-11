package main

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func endWelcomeGifts(t *testing.T, s *store) {
	t.Helper()
	_, err := s.do("SET", s.prefix+"welcome:count", 1000)
	must(t, err)
}

func TestLastWelcomeGift(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := s.prefix + "welcome:count"
	_, err := s.do("SET", key, 998)
	must(t, err)
	_, err = s.run(accounts, "register", now, "early", digest(token()), "once", "local", "local", 192)
	must(t, err)
	balance(t, s, "early", 42)
	// Neither an existing username nor a reused signup proof takes a place.
	_, err = s.run(accounts, "register", now, "early", digest(token()), token(), "local", "local", 192)
	refused(t, err)
	_, err = s.run(accounts, "register", now, "retry", digest(token()), "once", "local", "local", 192)
	refused(t, err)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := s.run(accounts, "register", now, name, digest(token()), token(), "local", "local", 192); err != nil {
				t.Error(err)
			}
		}(fmt.Sprintf("reader%d", i))
	}
	wg.Wait()
	winners := 0
	for i := 0; i < 6; i++ {
		u, err := s.lookup(fmt.Sprintf("reader%d", i))
		must(t, err)
		if u.Welcome {
			winners++
			balance(t, s, u.Name, 42)
		} else {
			balance(t, s, u.Name, 0)
		}
		if u.Founder || u.Mod {
			t.Fatal("welcome gift changed roles")
		}
	}
	n, err := redis.Int(s.do("GET", key))
	must(t, err)
	if n != 1000 || winners != 1 {
		t.Fatalf("%d gifts recorded, %d winners of last place", n, winners)
	}
}

func TestMiningLimit(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "reader", digest(token()), token(), "local", "local", 192)
	must(t, err)
	key := s.prefix + "u:reader"
	_, err = s.do("HSET", key, "balance", 99, "reading", 600)
	must(t, err)
	state, err := s.run(accounts, "reading", now+600, "reader")
	must(t, err)
	if state != "ready" {
		t.Fatal("mining should be active at 99")
	}
	// A transfer can arrive while a valid proof is being computed.
	_, err = s.do("HINCRBY", key, "balance", 1)
	must(t, err)
	_, err = s.run(accounts, "visit", now+601, "reader", now+600)
	refused(t, err)
	balance(t, s, "reader", 100)
	state, err = s.run(accounts, "reading", now+1200, "reader")
	must(t, err)
	if state != "full" {
		t.Fatal("mining should pause at 100")
	}
	_, err = s.do("HINCRBY", key, "balance", -1)
	must(t, err)
	state, err = s.run(accounts, "reading", now+1200, "reader")
	must(t, err)
	if state != "ready" {
		t.Fatal("mining did not resume after spending")
	}
	result, err := s.run(accounts, "visit", now+1200, "reader", now+1200)
	must(t, err)
	if result != "100:1" {
		t.Fatalf("expected a final one-point reward, got %q", result)
	}
	balance(t, s, "reader", 100)
}

func TestMiningAwardWithHold(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "reader")
	key := s.prefix + "u:reader"
	_, err := s.do("HSET", key, "balance", 95, "reading", 600)
	must(t, err)
	_, err = s.run(communities, "propose", now, "reader", "music", 2)
	must(t, err)
	state, err := s.run(accounts, "reading", now+600, "reader")
	must(t, err)
	if state != "ready" {
		t.Fatal("expected a mining challenge")
	}
	// Another credit arrives while the proof is running. Count the 8 held
	// for the proposal and announce only what this proof actually added.
	_, err = s.do("HINCRBY", key, "balance", 3)
	must(t, err)
	result, err := s.run(accounts, "visit", now+601, "reader", now+600)
	must(t, err)
	if result != "92:2" {
		t.Fatalf("expected a two-point reward, got %q", result)
	}
	checkFunds(t, s, "reader", 92, 8)
}

func TestNewAccountPrivileges(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	_, err := s.run(accounts, "register", now, "member", digest(token()), token(), "local", "local", 192)
	must(t, err)
	post := &item{content: content{Title: "Fresh story"}}
	_, err = s.insert(post, "writer", "", "", now)
	must(t, err)
	_, err = s.run(votes, "down", now, "member", post.ID, 3)
	must(t, err)
	_, err = s.run(accounts, "pass", now, "member")
	must(t, err)
	_, err = s.run(accounts, "pass", now+1, "member")
	refused(t, err)
	_, err = s.run(communities, "propose", now, "writer", "demo", 2)
	must(t, err)
	_, err = s.run(communities, "back", now, "member", "demo", 2)
	must(t, err)
	// Simulate the end of each cooldown, without waiting in the test.
	for i := 0; i < 3; i++ {
		if i > 0 {
			_, err = s.do("DEL", s.prefix+"cool:comment:member")
			must(t, err)
		}
		_, err = s.insert(&item{Root: post.ID, Parent: post.ID, content: content{Text: "Reply"}}, "member", "", "", now)
		must(t, err)
	}
	balance(t, s, "member", 16)
}
