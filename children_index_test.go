package main

import (
	"slices"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestChildrenIndexUpgrade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "author")
	post := func(root, parent int64) int64 {
		t.Helper()
		it := &item{Root: root, Parent: parent, content: content{Text: "Discussion"}}
		_, err := s.insert(it, "author", "", "", now)
		must(t, err)
		return it.ID
	}
	root := post(0, 0)
	parent := post(root, root)
	deleted := post(root, parent)
	_, err := s.run(moderate, "delete", now, "author", deleted, "", 0)
	must(t, err)
	_, err = s.do("SET", s.prefix+"seq", 200)
	must(t, err)
	reply := post(root, parent)
	children := func(id int64, want ...int64) {
		t.Helper()
		got, err := redis.Int64s(s.do("ZRANGE", s.prefix+"children:"+num(id), 0, -1))
		must(t, err)
		if !slices.Equal(got, want) {
			t.Fatalf("children of %d: got %v, want %v", id, got, want)
		}
	}
	children(root)
	children(parent, deleted, reply)
	key := s.prefix + "children:" + num(parent)
	_, err = s.do("DEL", key)
	must(t, err)
	upgrade := script("children_upgrade")
	cursor, err := s.run(upgrade)
	must(t, err)
	if cursor == "done" {
		t.Fatal("upgrade exceeded the batch size")
	}
	children(parent, reply)
	during := post(root, parent)
	must(t, s.upgrade(upgrade))
	must(t, s.upgrade(upgrade))
	children(root)
	children(parent, deleted, reply, during)
	seq, err := redis.Int64(s.do("ZSCORE", key, reply))
	must(t, err)
	if seq != 4 {
		t.Fatalf("reply indexed at sequence %d, want 4", seq)
	}
}
