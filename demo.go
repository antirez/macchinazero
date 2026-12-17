package main

import (
	"fmt"
	"sort"
	"time"

	"github.com/gomodule/redigo/redis"
)

// Demo records go through the same submission path, including real thread
// indexes. The sample names have random, discarded credentials.
func (s *store) seed() error {
	if s.prefix != "mzdemo:" {
		return fmt.Errorf("refusing to seed a live namespace")
	}
	if exists, err := redis.Bool(s.do("EXISTS", s.prefix+"seq")); err != nil || exists {
		return err
	}
	now := time.Now().Unix()
	names := []string{"marta", "paolop", "bitwise", "livia", "nico", "fede", "ada64", "gabriele", "turingia", "teo", "bytecode", "sara"}
	for _, name := range names {
		if _, err := s.run(accounts, "founder", now-100*86400, name, digest(token())); err != nil {
			return err
		}
	}
	for i, sub := range []string{"systems", "hardware", "italy", "apple", "science", "retro", "design", "opensource"} {
		for j, op := range []string{"propose", "back", "back"} {
			if _, err := s.run(communities, op, now-15*86400, names[i+j], sub, 2); err != nil {
				return err
			}
		}
	}
	stories := []struct {
		title, link, sub, text string
		score, ago             int
	}{
		{"Redis internals, one data structure at a time", "https://redis.io/docs/latest/operate/oss_and_stack/reference/internals/", "", "", 128, 73},
		{"A tour of the Olivetti design archive", "https://www.archiviostoricolivetti.it/", "design", "", 94, 49},
		{"Show MZ: A homebrew computer built around the 6502", "", "", "I built a small 6502 machine on a breadboard over the winter. It boots into a monitor and can load a program over serial. The hardest part was finding a bad connection on the address bus. What would you build next?", 76, 116},
		{"The Italian public software catalogue", "https://developers.italia.it/en/software", "", "", 57, 38},
		{"Ask MZ: What are you hacking on this weekend?", "", "", "Links, half-finished experiments and stories of things that didn’t work are welcome.", 63, 147},
		{"How SQLite stores a database in a single file", "https://www.sqlite.org/fileformat.html", "systems", "", 87, 312},
		{"An illustrated guide to the Commodore 64 memory map", "https://www.c64-wiki.com/wiki/Memory_Map", "", "", 42, 105},
		{"Mapping the night sky with Gaia’s public data", "https://gea.esac.esa.int/archive/", "science", "", 39, 133},
		{"Writing a small operating system in 1,000 lines", "https://operating-system-in-1000-lines.vercel.app/en/", "systems", "", 34, 122},
		{"Restoring the first Macintosh, one capacitor at a time", "", "apple", "I found an early compact Mac in a repair shop outside Bologna. Has anyone here repaired the analogue board?", 29, 124},
		{"A visual history of the Milan metro map", "https://www.metromilano.it/", "italy", "", 17, 86},
		{"Go’s memory model", "https://go.dev/ref/mem", "systems", "", 11, 156},
		{"Building a digital archive of Italian radio", "", "retro", "Which formats would you use for storing recordings and searchable transcripts?", 8, 180},
		{"The Apollo guidance computer source code", "https://github.com/chrislgarry/Apollo-11", "", "", 5, 210},
		{"Ask MZ: Which small tools have stayed with you for a decade?", "", "", "I keep coming back to awk and a handful of shell scripts. What has survived your last few changes of hardware?", 1, 9},
	}
	replies := []string{
		"The most interesting part for me was how much the layout changes once the data stops fitting in cache.",
		"I ran a small test on my laptop and found the same thing. Even the order of the fields made a measurable difference.",
		"Did you pin the benchmark to one core? The efficiency cores can make those numbers quite noisy.",
		"Yes. I also kept the input fixed between runs and checked the distribution instead of taking the fastest run.",
		"I would love a follow-up that looks at the trade-offs on a machine with very little memory.",
		"There is a useful historical parallel in the way the early home computers shared memory between the CPU and the display.",
		"Something I learned the hard way: start with a trace of a real workload. My synthetic test was mostly measuring the allocator.",
		"Is there a local meetup where we could try this together? I’m in Turin and can bring hardware.",
		"There’s a group meeting in Bologna next month. We usually leave a few tables open for projects.",
		"Please write up the results if you do. A short list of the mistakes would be especially helpful.",
		"One small addition to the discussion above. A cold start and a steady workload can give completely different answers.",
		"I came back to this after trying it on an old laptop. The simpler solution really does hold up.",
	}
	// Each entry represents one comment. Repeated choices come from different
	// readers. Leave some comments empty so the first reaction is testable too.
	reactions := [][]string{
		{"love", "love", "fun", "insightful", "insightful", "insightful", "thanks", "wtf", "sad"},
		{"insightful", "thanks", "thanks"},
		nil,
		{"love"},
		{"love", "fun", "love", "thanks"},
		{"insightful", "insightful"},
		{"fun", "wtf", "sad"},
		nil,
		{"love", "thanks"},
		{"thanks"},
		nil,
		{"love", "love", "insightful", "thanks"},
	}
	// Replay in timestamp order so publication cursors and New agree.
	type event struct {
		at           int64
		story, reply int
	}
	var events []event
	counts := []int{12, 7, 9, 3, 11, 6, 4, 2, 5, 0, 1, 3, 0, 1, 0}
	for i, story := range stories {
		ts := now - int64(story.ago*60)
		for j := 0; j <= counts[i]; j++ {
			when := ts + int64(j)*(now-ts)/int64(counts[i]+1)
			events = append(events, event{when, i, j - 1})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].at < events[j].at })
	roots := make([]int64, len(stories))
	parents := make([]int64, len(stories))
	for _, event := range events {
		i, j := event.story, event.reply
		if j < 0 {
			story := stories[i]
			it := &item{Sub: story.sub, content: content{story.title, story.link, story.text}}
			if _, err := s.insert(it, names[i%len(names)], "", "", event.at); err != nil {
				return err
			}
			if _, err := s.do("HSET", s.prefix+"i:"+num(it.ID), "score", story.score); err != nil {
				return err
			}
			roots[i], parents[i] = it.ID, it.ID
			continue
		}
		if j == 4 || j == 5 || j == 6 || j == 7 || j == 10 {
			parents[i] = roots[i]
		}
		msg := &item{Root: roots[i], Parent: parents[i], content: content{Text: replies[(j+i*3)%len(replies)]}}
		author := (i + j + 3) % len(names)
		if _, err := s.insert(msg, names[author], "", "", event.at); err != nil {
			return err
		}
		for k, op := range reactions[(i+j)%len(reactions)] {
			reader := names[(author+1+k)%len(names)]
			if _, err := s.run(votes, op, now, reader, msg.ID); err != nil {
				return err
			}
		}
		parents[i] = msg.ID
	}
	for _, name := range names {
		if _, err := s.do("HSET", s.prefix+"u:"+name, "founder", 0, "mod", 0, "balance", 16); err != nil {
			return err
		}
		if _, err := s.do("ZREM", s.prefix+"site-founders", name); err != nil {
			return err
		}
	}
	return nil
}
