package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gomodule/redigo/redis"
	"macchinazero.com/internal/miniere"
)

// A live frame is disposable. Only the normal turn script changes the board,
// charges players or awards a prize. Missing frames never block a game.
func (q *request) mineChannel(id string) string { return q.prefix + "miniere:1:live:" + id }

func (q *request) minePublish(c redis.Conn, id string, frame []int) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	_, err = c.Do("PUBLISH", q.mineChannel(id), data)
	return err
}

func (q *request) mineLive(f url.Values, watch bool) error {
	id := f.Get("id")
	if q.User == nil || id == "" || len(id) > 64 {
		return missing()
	}
	v, err := q.mineState("live", id, nil, 0)
	if err != nil {
		return err
	}
	if v.ID != id || v.Status != "play" || v.Practice || (v.Board.Reason != "" && (!watch || v.ChatUntil <= q.Now)) {
		q.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if watch {
		return q.mineWatch(v)
	}
	// A pose can arrive after the clock runs out but before the next
	// board poll advances the revision. Discard either kind of stale pose.
	if v.Now >= v.Deadline || f.Get("rev") != strconv.Itoa(v.Rev) {
		q.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	frame, ok := v.frame(f.Get("pose"))
	if !ok {
		return bad("Invalid game movement.")
	}
	c := q.primary.Get()
	defer c.Close()
	if err = q.minePublish(c, id, frame); err != nil {
		q.w.WriteHeader(http.StatusServiceUnavailable)
		return nil
	}
	q.w.WriteHeader(http.StatusNoContent)
	return nil
}

// Validate even cosmetic movement. Never relay arbitrary user bytes, HTML,
// user IDs or a caller-selected channel. Walking height comes from the board.
func (v *mineView) frame(raw string) ([]int, bool) {
	if len(raw) > 100 {
		return nil, false
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 10 {
		return nil, false
	}
	frame := []int{v.Rev, v.Seat}
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < -90 || n > miniere.Width {
			return nil, false
		}
		frame = append(frame, n)
	}
	x, angle, weapon, target, power, mode := frame[2], frame[3], frame[4], frame[5], frame[6], frame[7]
	unset := target == -1 && (weapon == miniere.Meteors || weapon == miniere.Drill || weapon == miniere.Teleport)
	if angle > 270 || weapon < 0 || weapon > miniere.Teleport || target < 0 && !unset || target >= miniere.Width || power < 0 || power > 100 {
		return nil, false
	}
	if mode == 2 {
		r := v.Retreat
		return frame, r != nil && v.LastSeat == v.Seat && v.Now >= r.At && v.Now < v.Ready && x >= r.Left && x < r.Left+len(r.Walk)
	}
	b := &v.Board
	if v.Seat != v.Actor || v.Now < v.Ready || v.Now >= v.Deadline || x < b.Left || x > b.Right {
		return nil, false
	}
	if weapon == miniere.Weapons {
		if b.Jumped {
			return nil, false
		}
	} else if !b.Available(weapon) {
		return nil, false
	} else if weapon == miniere.Teleport && !unset && !b.CanTeleport(target, frame[9]) {
		return nil, false
	} else if weapon == miniere.Meteors && frame[8] != -1 && frame[8] != 1 {
		return nil, false
	}
	if mode == 1 {
		// The committed rope action will replay the complete control history.
		if weapon != miniere.Weapons || frame[8] < 0 || frame[8] >= miniere.Width || frame[9] < 0 || frame[9] > miniere.Height {
			return nil, false
		}
		// After release the anchor is (0,0). Never show an attached rope
		// in empty sky to spectators, even when a player has an old tab.
		if ax, ay := frame[10], frame[11]; (ax != 0 || ay != 0) && !b.Rock.Solid(ax, ay) {
			return nil, false
		}
	} else if mode != 0 {
		return nil, false
	}
	return frame, true
}

// A short streaming POST keeps the CSRF token out of URLs. Use a dedicated
// connection, never hold one of the site's Redis pool slots while waiting.
// Refresh before the HTTP write deadline to recheck the session and seat.
func (q *request) mineWatch(v *mineView) error {
	c, err := q.primary.Dial()
	if err != nil {
		return err
	}
	defer c.Close()
	sub := redis.PubSubConn{Conn: c}
	if err = sub.Subscribe(q.mineChannel(v.ID)); err != nil {
		return err
	}
	if _, ok := sub.Receive().(redis.Subscription); !ok {
		q.w.WriteHeader(http.StatusServiceUnavailable)
		return nil
	}
	// A watch normally blocks in Redis for up to ten seconds. Wake it on
	// shutdown so the systemd socket can hand new requests to the next
	// process immediately. This connection owns no game state.
	closeWatch := func() { c.Close() }
	stop := context.AfterFunc(q.r.Context(), closeWatch)
	defer stop()
	stopDrain := context.AfterFunc(q.watchCtx, closeWatch)
	defer stopDrain()
	h := q.w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("X-Accel-Buffering", "no")
	ctl := http.NewResponseController(q.w)
	// Recover any notification in the subscribe gap, even after the last
	// board poll. Only sequence numbers travel on the motion channel.
	hello, err := redis.Ints(q.do("HMGET", q.prefix+"miniere:1:game:"+v.ID, "rev", "chatSeq"))
	if err != nil {
		return err
	}
	if hello[1] == 0 {
		hello = hello[:1]
	}
	if err = json.NewEncoder(q.w).Encode(hello); err != nil || ctl.Flush() != nil {
		return nil
	}
	end := time.Now().Add(10 * time.Second)
	for {
		remaining := time.Until(end)
		if remaining <= 0 {
			return nil
		}
		msg, ok := sub.ReceiveWithTimeout(remaining).(redis.Message)
		if !ok {
			return nil
		}
		if _, err = q.w.Write(append(msg.Data, '\n')); err != nil || ctl.Flush() != nil {
			return nil
		}
	}
}

// The arcade badge and match picker share one short-lived, anonymous
// snapshot. Neither needs a session lookup or an extra Redis query per tab.
type mineLobby struct {
	sync.Mutex
	at     int64
	counts []int
}

func (a *app) mineCounts(now int64) []int {
	l := &a.mineLobby
	l.Lock()
	defer l.Unlock()
	if l.at != now {
		c := a.primary.Get()
		l.counts, _ = redis.Ints(mines.Do(c, a.prefix, "queues", "", "", now, minePrice))
		c.Close()
		l.at = now
	}
	return l.counts
}

func (a *app) mineOccupancy(w http.ResponseWriter, now int64) {
	if a.room != nil && a.room.active.Load() {
		w.Header().Set("X-Chat-Active", "1")
	}
	counts := a.mineCounts(now)
	if len(counts) != 3 {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=2")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(counts)
}
