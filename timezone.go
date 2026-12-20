package main

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/gomodule/redigo/redis"
)

// UTC plus the sorted location column of the public-domain IANA zone.tab.
// Use the same choices on the server and in the form. Never accept host-local
// time, abbreviations or an arbitrary path passed to LoadLocation.
//
//go:embed locales/timezones.txt
var zoneList string

var timeZones = strings.Fields(zoneList)

func loadZone(name string) (*time.Location, error) {
	if name == "UTC" {
		return time.UTC, nil
	}
	if _, ok := slices.BinarySearch(timeZones[1:], name); !ok {
		return nil, bad("Unknown time zone.")
	}
	return time.LoadLocation(name)
}

// Each request keeps its own immutable location. This single cache entry is
// also a hint to background jobs, which check it inside the Redis mutation.
func (s *store) locationFor(name string) (*time.Location, error) {
	if name == "" {
		name = "UTC"
	}
	if loc := s.zone.Load(); loc != nil && loc.String() == name {
		return loc, nil
	}
	loc, err := loadZone(name)
	if err == nil {
		s.zone.Store(loc)
	}
	return loc, err
}

func (q *request) siteLocation() *time.Location {
	if q.zone == nil {
		return time.UTC
	}
	return q.zone
}

func (q *request) TimeZone() string    { return q.siteLocation().String() }
func (q *request) TimeZones() []string { return timeZones }
func (q *request) ZoneLabel() string {
	if name := q.TimeZone(); name != "UTC" {
		return "(" + name + ")"
	}
	return "UTC"
}

func (q *request) ZoneOffset() int {
	_, offset := time.Unix(q.Now, 0).In(q.siteLocation()).Zone()
	return offset
}

// Use the calendar date at the event, even on a 23- or 25-hour day. The
// number also encodes a date-only receipt, independent of later zone edits.
func civilDay(t time.Time) int64 {
	_, offset := t.Zone()
	return (t.Unix() + int64(offset)) / 86400
}

func dayStart(t time.Time) int64 {
	year, month, day := t.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, t.Location())
	// A clock jump may skip midnight or repeat it. Take the first instant
	// belonging to this date, including zones that change at midnight.
	if civilDay(start) < civilDay(t) {
		_, next := start.ZoneBounds()
		return next.Unix()
	}
	if prev := start.Add(-time.Second); civilDay(prev) == civilDay(t) {
		_, offset := prev.Zone()
		return civilDay(t)*86400 - int64(offset)
	}
	return start.Unix()
}

var changeZone = script("timezone", "authority", "modlog")

func (s *store) initTimeZone(name string) error {
	loc, err := loadZone(name)
	if err != nil {
		return fmt.Errorf("unsupported -timezone %q: %w", name, err)
	}
	now := time.Now().Unix()
	_, err = s.run(changeZone, "", now, name, "UTC", now/86400-civilDay(time.Unix(now, 0).In(loc)))
	return err
}

func (q *request) setTimeZone(name string) error {
	if !q.User.FounderOf("") {
		return &problem{403, "Only Home founders can change the site time zone."}
	}
	loc, err := loadZone(name)
	if err != nil {
		return err
	}
	now := time.Unix(q.Now, 0)
	delta := civilDay(now.In(q.siteLocation())) - civilDay(now.In(loc))
	if _, err := q.run(changeZone, q.viewer(), q.Now, name, q.TimeZone(), delta); err != nil {
		return err
	}
	return q.redirect("/account?saved=timezone#site-settings")
}

// Register the position of the event timestamp with the Lua helper so
// every daily counter uses the time of its own mutation.
var calendarScripts = make(map[*redis.Script]int)

func calendarScript(name string, timestamp int, helpers ...string) *redis.Script {
	sc := script(name, append([]string{"calendar"}, helpers...)...)
	calendarScripts[sc] = timestamp
	return sc
}

func (s *store) runCalendar(c redis.Conn, sc *redis.Script, args []any, now int64) (string, error) {
	loc := s.zone.Load()
	if loc == nil {
		loc = time.UTC
	}
	for range 2 {
		t := time.Unix(now, 0).In(loc)
		data := append(args, loc.String(), civilDay(t), dayStart(t))
		result, err := redis.String(sc.Do(c, data...))
		// Only this explicit pre-write refusal is safe to retry.
		name, stale := strings.CutPrefix(result, "@timezone:")
		if err != nil || !stale {
			return result, err
		}
		if loc, err = s.locationFor(name); err != nil {
			return "", err
		}
	}
	return "", bad("The site time zone changed. Please try again.")
}
