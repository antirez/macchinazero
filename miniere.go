package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"html/template"
	random "math/rand/v2"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gomodule/redigo/redis"
	"macchinazero.com/internal/miniere"
)

const (
	minePrice       = 5
	mineShare       = 4 // One point of each entry leaves circulation.
	mineTurnSeconds = 45
	mineOffline     = 10 // Seconds without a game heartbeat before routing a new turn elsewhere.
	mineMissLimit   = 3
)

var mines = script("miniere", "ledger", "mine_rating")

// The server owns the board. Only the most recent replay is needed, since
// every reply also includes a complete snapshot for reconnecting clients.
type mineRound struct {
	Board           miniere.Board
	Last            *miniere.Shot
	Ready, Deadline int64
	Next            [2]int // Round-robin player within each crew, independent of surviving miners.
	Relay           int    `json:",omitempty"` // Substitute seat + 1. Keep the scheduled rotation intact.
	LastSeat        int
	Out             uint8        // Forfeited seats never receive prizes or another turn.
	Retreat         *mineRetreat `json:",omitempty"`

	// Private room metadata. Positive values are last contact times. Once
	// offline, -1 and -2 count missed turns until the next contact.
	kicks    uint8 // Pending administrative forfeits, checked again at commit.
	presence [8]int64
	missed   [][2]int64 // (seat, observed presence), checked again when saving
}

type mineRetreat struct {
	Left        int
	Walk        []int
	At, Handoff int64
}

type mineElo struct {
	Rating, Delta int
}

type mineView struct {
	ChatSeq                     int   `json:",omitempty"`
	ChatUntil                   int64 `json:",omitempty"`
	Status, ID, Ticket          string
	Players                     []string        // Alternating gold and blue, in turn order.
	Avatars                     []template.HTML `json:",omitempty"`
	You, Seat, Actor, Rev, Size int
	Practice                    bool
	Paired                      bool  `json:",omitempty"`
	Queues                      []int `json:",omitempty"`
	Now, Balance                int64
	Misses                      [8]int             // Always zero. Already-open v31 clients index this field.
	BalanceSeq, Held            int64
	Elo                         *mineElo           `json:",omitempty"`
	Landings                    [][2]miniere.Point `json:",omitempty"`
	Original                    *miniere.Terrain   `json:",omitempty"`
	*mineRound
}

func (q *request) minePlayer() string {
	if q.User != nil {
		return q.User.Name
	}
	// Guests may practice. A guest cookie is never a paid seat or a byline.
	return "~" + q.sign("practice", q.CSRF, "")
}

func (q *request) mineHTML(template string, data any) error {
	if q.renew {
		if err := q.renewSession(); err != nil {
			return err
		}
	}
	q.w.Header().Set("Content-Security-Policy", contentSecurityPolicy+"; font-src 'self'")
	q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	return q.templates().ExecuteTemplate(q.w, template, data)
}

func (q *request) minePage() error {
	return q.mineHTML("miniere", struct {
		*request
		Price, Prize         int
		AirTurn, SuddenDeath int
		Ticket               string
	}{q, minePrice, 2 * mineShare, miniere.AirTurn, miniere.SuddenDeath, q.issue("miniere", q.CSRF, q.Now)})
}

var mineLeaders = script("mine_leaderboard")

type mineLeader struct {
	Rank                     int
	Name                     string
	Elo, Wins, Draws, Losses int
}

func (q *request) mineLeaderboard() error {
	viewer := q.viewer()
	c := q.primary.Get()
	rows, err := redis.Values(mineLeaders.Do(c, q.prefix, viewer))
	c.Close()
	if err != nil {
		return err
	}
	leaders := make([]mineLeader, len(rows))
	for i, row := range rows {
		fields, err := redis.Values(row, nil)
		if err != nil {
			return err
		}
		r := &leaders[i]
		if _, err := redis.Scan(fields, &r.Rank, &r.Name, &r.Elo, &r.Wins, &r.Draws, &r.Losses); err != nil {
			return err
		}
	}
	return q.mineHTML("mineLeaderboard", struct {
		Viewer  string
		Leaders []mineLeader
	}{viewer, leaders})
}

func (q *request) mineState(op, id string, round *mineRound, rev int) (*mineView, error) {
	return q.mineMatch(op, id, round, rev, 2)
}

func (r *mineRound) actor() int {
	if r.Relay != 0 {
		return r.Relay - 1
	}
	side := r.Board.Side()
	return side + 2*r.Next[side]
}

func (q *request) mineMatch(op, id string, round *mineRound, rev, size int) (*mineView, error) {
	// A suspension can land between a shot and its commit. Whichever client
	// sees the pending seats first settles them using the regular revision gate.
	v, err := q.mineStep(op, id, round, rev, size)
	for err == nil && v.Status == "play" && v.kicks != 0 && v.Board.Reason == "" {
		for seat := range v.Size {
			if v.kicks&(1<<seat) == 0 || v.Out&(1<<seat) != 0 || v.Board.Reason != "" {
				continue
			}
			v.Seat = seat
			_, err = v.advance("leave", url.Values{"id": {v.ID}})
			if err != nil {
				return nil, err
			}
			v.Actor = v.actor()
		}
		v, err = q.mineStep("save", v.ID, v.mineRound, v.Rev, v.Size)
	}
	return v, err
}

func (q *request) mineStep(op, id string, round *mineRound, rev, size int) (*mineView, error) {
	var kicks uint8
	var raw, missed []byte
	var out uint8
	var order string
	var result, reason string
	var turns int
	var seed uint32
	var actor, previous int
	var ready int64
	if round != nil {
		actor, ready = round.actor(), round.Ready
		previous = actor
		if round.Last != nil {
			previous = round.LastSeat
		}
		out = round.Out
		kicks = round.kicks
		if op == "ready" && size > 2 {
			for _, i := range random.Perm(size) {
				order += strconv.Itoa(i + 1)
			}
		}
		var err error
		raw, err = json.Marshal(round)
		if err != nil {
			return nil, err
		}
		if len(round.missed) > 0 {
			missed, err = json.Marshal(round.missed)
			if err != nil {
				return nil, err
			}
		}
		if round.Board.Reason != "" {
			result = strconv.Itoa(round.Board.Winner)
			reason, turns, seed = round.Board.Reason, round.Board.Turn, round.Board.Seed
		}
	}
	player := q.minePlayer()
	c := q.primary.Get()
	defer c.Close()
	row, err := redis.Strings(mines.Do(c, q.prefix, op, player, id, q.Now, minePrice, raw, rev, result, mineShare, size, order, int(out), reason, turns, seed, actor, previous, ready, missed, int(kicks)))
	if err != nil {
		return nil, err
	}
	if row[0][0] == '!' {
		return nil, bad(row[0][1:])
	}
	v := &mineView{Status: row[0], Now: q.Now}
	if q.User != nil {
		v.Balance, v.BalanceSeq, v.Held = q.User.Balance, q.User.BalanceSeq, q.User.Held
		if (op == "ready" || op == "save") && v.Status == "play" {
			fields, err := redis.Values(c.Do("HMGET", q.prefix+"u:"+player, "balance", "tx", "held"))
			if err != nil {
				return nil, err
			}
			if _, err := redis.Scan(fields, &v.Balance, &v.BalanceSeq, &v.Held); err != nil {
				return nil, err
			}
		}
	}
	if v.Status == "lobby" || v.Status == "retry" {
		return v, nil
	}
	v.ID = row[1]
	if v.Status == "start" {
		v.Size, err = strconv.Atoi(row[2])
		return v, err
	}
	if v.Status == "waiting" {
		v.Paired = row[2] == "paired"
		v.Size, err = strconv.Atoi(row[3])
		v.Players = strings.Split(row[4], ",")
		return v, err
	}
	if v.Status == "play" {
		v.Players = strings.Split(row[2], ",")
		v.Size = len(v.Players)
		v.Seat = slices.Index(v.Players, player)
		v.You = v.Seat % 2
		if v.Size == 1 {
			v.Practice = true
			v.Players = []string{q.lang.text("miniere.you"), "CPU"}
		}
		v.Rev, err = strconv.Atoi(row[3])
		if err != nil {
			return nil, err
		}
		v.mineRound = &mineRound{}
		v.Board.Played = -1
		if err = json.Unmarshal([]byte(row[4]), v.mineRound); err != nil {
			return nil, err
		}
		// Rooms opened before the clock update used a 16-turn grace period.
		// Preserve progress, especially if lava has already started rising.
		if v.Board.Played < 0 {
			v.Board.Played = int64(min(v.Board.Turn, 16)) * miniere.SuddenDeath / 16
		}
		if row[5] != "" {
			if err = json.Unmarshal([]byte(row[5]), &v.Elo); err != nil {
				return nil, err
			}
		}
		v.ChatSeq, err = strconv.Atoi(row[6])
		if err != nil {
			return nil, err
		}
		v.ChatUntil, err = strconv.ParseInt(row[7], 10, 64)
		if err != nil {
			return nil, err
		}
		v.Actor = v.actor()
		v.kicks = uint8(number(row[8]))
		for i, value := range row[9:] {
			v.presence[i], err = strconv.ParseInt(value, 10, 64)
			if err != nil {
				return nil, err
			}
		}
		if v.Size <= 2 && v.Last != nil {
			v.LastSeat = v.Last.Shooter / miniere.Crew
		}
		if op == "save" && v.Rev > rev && !v.Practice {
			q.minePublish(c, id, []int{v.Rev})
		}
	}
	return v, nil
}

func mineMove(f url.Values) (miniere.Move, error) {
	var m miniere.Move
	if f.Has("approach") {
		n, err := strconv.Atoi(f.Get("approach"))
		if err != nil || n != 1 && n != -1 {
			return m, bad("Invalid approach.")
		}
		m.Approach = n
	}
	if f.Has("fuse") {
		n, err := strconv.Atoi(f.Get("fuse"))
		if err != nil || n < 1 || n > 3 {
			return m, bad("Invalid grenade fuse.")
		}
		m.Fuse = n
	}
	for k, dst := range map[string]*int{"x": &m.X, "angle": &m.Angle, "power": &m.Power, "weapon": &m.Weapon, "target": &m.Target} {
		n, err := strconv.Atoi(f.Get(k))
		if err != nil {
			return m, bad("Invalid shot.")
		}
		*dst = n
	}
	if m.Weapon == miniere.Teleport {
		y, err := strconv.Atoi(f.Get("targetY"))
		if err != nil {
			return m, bad("Invalid landing.")
		}
		m.TargetY = y
	}
	return m, nil
}

// The shooter can reposition once on the post-blast terrain. The reserved
// time expires even if the player disconnects. Never consume the rival's clock.
func (v *mineView) retreat(f url.Values) (bool, error) {
	s := v.Last
	x, err := strconv.Atoi(f.Get("x"))
	if s == nil || v.LastSeat != v.Seat || v.Now < v.Retreat.At || err != nil ||
		x < v.Retreat.Left || x >= v.Retreat.Left+len(v.Retreat.Walk) {
		return false, bad("Invalid retreat.")
	}
	s.Exit = v.Board.Retreat(s.Shooter, x)
	v.Ready = max(v.Now, v.Retreat.Handoff) + 1 + int64(len(s.Exit))/60
	v.Retreat = nil
	if !v.Practice {
		v.Deadline = v.Ready + mineTurnSeconds
	}
	return true, nil
}

func (v *mineView) rotate(side int) {
	for range v.Size / 2 {
		v.Next[side] = (v.Next[side] + 1) % (v.Size / 2)
		if v.Out&(1<<(side+2*v.Next[side])) == 0 {
			return
		}
	}
}

func (v *mineView) passTurn() {
	v.Last, v.Retreat = nil, nil
	v.Board.Skip()
	v.Ready, v.Deadline = v.Now, v.Now+mineTurnSeconds
}

func (v *mineView) forfeit(seat int, reason string) {
	side := seat % 2
	if v.Size > 2 {
		v.Out |= 1 << seat
		for i := side; i < v.Size; i += 2 {
			if v.Out&(1<<i) != 0 {
				continue
			}
			if seat == v.Actor {
				v.passTurn()
			} else if side != v.Board.Side() && side+2*v.Next[side] == seat {
				v.rotate(side)
			}
			return
		}
	}
	v.Last, v.Retreat = nil, nil
	v.Board.Reason, v.Board.Winner = reason, 1-side
}

func (v *mineView) missedOffline(seat int) bool {
	last := v.presence[seat]
	v.missed = append(v.missed, [2]int64{int64(seat), last})
	return last <= 1-mineMissLimit
}

// Only at the start of a new turn. Hand the full turn to the next
// connected teammate without consuming that teammate's scheduled turn.
func (v *mineView) routeTurn() {
	seat := v.actor()
	if v.presence[seat] > v.Now-mineOffline {
		return
	}
	for offset := 2; offset < v.Size; offset += 2 {
		other := (seat + offset) % v.Size
		if v.Out&(1<<other) == 0 && v.presence[other] > v.Now-mineOffline {
			v.Relay = other + 1
			if v.missedOffline(seat) {
				v.Out |= 1 << seat
			}
			return
		}
	}
}

// Only completed turns rotate the controller. A jump, rope ride or
// retreat stays with the same player, even on a shared crew.
func (v *mineView) advance(op string, f url.Values) (bool, error) {
	turn, side := v.Board.Turn, v.Board.Side()
	// Resolve every turn-ending action with the same server clock. A late
	// poll costs at most one turn. Replays and retreats precede Ready.
	played := v.Board.Played
	until := v.Now
	if !v.Practice {
		until = min(until, v.Deadline)
	} else if side == 1 {
		until = v.Ready // Browser suspension isn't CPU thinking time.
	}
	v.Board.Played = min(miniere.SuddenDeath, played+max(1, until-v.Ready))
	changed, err := v.act(op, f)
	if v.Board.Turn == turn {
		v.Board.Played = played
	} else if v.Size > 2 {
		v.Relay = 0
		v.rotate(side)
		if v.Board.Reason == "" {
			v.routeTurn()
		}
	}
	return changed, err
}

func (v *mineView) act(op string, f url.Values) (bool, error) {
	b := &v.Board
	if b.Reason != "" {
		return false, nil
	}
	practice := v.Practice
	side := b.Side()
	if v.Now >= v.Ready {
		v.Retreat = nil
	} else if v.Retreat != nil && op == "retreat" && f.Get("id") == v.ID && f.Get("rev") == strconv.Itoa(v.Rev) {
		return v.retreat(f)
	}
	if op == "leave" && f.Get("id") == v.ID {
		v.forfeit(v.Seat, "Forfeit")
		return true, nil
	}
	// A player who checked in at any point in this turn can miss as
	// many shots as they like. A late poll still passes only one turn.
	if !practice && v.Now >= v.Deadline {
		if v.presence[v.Actor] < v.Ready && v.missedOffline(v.Actor) {
			v.forfeit(v.Actor, "Disconnected")
		} else {
			v.passTurn()
		}
		return true, nil
	}
	if v.Now < v.Ready {
		return false, nil
	}
	var m miniere.Move
	if practice && side == 1 {
		m = b.CPU()
	} else {
		if (op != "fire" && op != "jump" && op != "rope") || f.Get("id") != v.ID || f.Get("rev") != strconv.Itoa(v.Rev) {
			return false, nil
		}
		if v.Seat != v.Actor {
			return false, bad("Wait for your turn.")
		}
		if op == "rope" {
			x, ex := strconv.Atoi(f.Get("x"))
			dx, eu := strconv.Atoi(f.Get("dx"))
			dy, ev := strconv.Atoi(f.Get("dy"))
			if ex != nil || eu != nil || ev != nil {
				return false, bad("Invalid rope aim.")
			}
			var casts []miniere.Point
			if raw := f.Get("casts"); raw != "" {
				if len(raw) > 512 || json.Unmarshal([]byte(raw), &casts) != nil {
					return false, bad("Invalid rope casts.")
				}
			}
			shot, ok := b.SwingChain(x, dx, dy, f.Get("keys"), casts)
			if !ok {
				return false, bad("No safe rope route. Try another angle.")
			}
			v.Last = &shot
			v.LastSeat = v.Actor
			if side != b.Side() || b.Reason != "" {
				v.Ready = v.Now + 1 + int64(shot.Landing)/60
				if !practice {
					v.Deadline = v.Ready + mineTurnSeconds
				}
			}
			return true, nil
		} else if op == "jump" {
			x, errX := strconv.Atoi(f.Get("x"))
			dir, errDir := strconv.Atoi(f.Get("dir"))
			m = miniere.Move{X: x, Jump: dir}
			if errX != nil || errDir != nil || dir == 0 || !b.Legal(m) {
				return false, bad("No safe landing there. Try moving first.")
			}
		} else {
			var err error
			m, err = mineMove(f)
			if err == nil && (m.Weapon == miniere.Meteors || m.Weapon == miniere.Drill) {
				if b.Turn < miniere.AirTurn {
					return false, bad("Air strikes unlock in round 4.")
				}
				if m.Weapon == miniere.Meteors && !f.Has("approach") {
					return false, bad("Reload Miniere to choose the meteor direction.")
				}
			}
			if err != nil || !b.Legal(m) {
				if m.Weapon == miniere.Teleport {
					return false, bad("Choose an open ledge above the lava.")
				}
				return false, bad("Invalid shot.")
			}
		}
	}
	previous := v.Last
	shooter := b.Active
	hp := b.Miners[shooter].HP
	shot := b.Play(m)
	shot.Shooter = shooter
	v.Last = &shot
	v.LastSeat = v.Actor
	if m.Jump != 0 {
		// Still the same turn. Never extend a player's deadline by jumping.
		if practice && side == 1 {
			v.Ready = v.Now + int64(len(shot.Route)+59)/60 + 1
		}
		return true, nil
	}
	frames := shot.End
	if !practice || side == 1 {
		frames += len(shot.Route) + 18 // Walk and line up the shot.
	}
	// A movement and shot can both happen between rival polls. Keep
	// the approach, including a locally predicted rope ride, in the replay.
	if previous != nil && previous.End == 0 && previous.Landing > 0 && previous.Shooter == shooter {
		shot.Route = append(previous.Route, shot.Route...)
		shot.Takeoff, shot.Landing = previous.Takeoff, previous.Landing
		shot.Rope = previous.Rope
		if shot.Rope != nil && !practice {
			frames += previous.Landing
		}
	}
	if practice {
		if side == 0 {
			frames += 105 // Give the CPU a moment to survey the damage.
		} else {
			frames += 42 // Extra aiming time before the CPU fires.
		}
	}
	v.Ready = v.Now + int64(frames+59)/60
	if m.Weapon != miniere.Teleport && b.Reason == "" && b.Miners[shooter].HP == hp && (!practice || side == 0) {
		left, walk := b.RetreatRange(shooter)
		if len(walk) > 1 {
			v.Retreat = &mineRetreat{left, walk, v.Now + int64(shot.End)/60, v.Ready}
			v.Ready = max(v.Ready, v.Now+int64(shot.End+59)/60+4)
		}
	}
	if !practice {
		v.Deadline = v.Ready + mineTurnSeconds
	}
	return true, nil
}

// A team roster is fixed once shuffled. Fetch the four or eight drawings
// in one pipeline when a tab enters the match, never on a turn or heartbeat.
func (q *request) minePortraits(players []string) ([]template.HTML, error) {
	c := q.primary.Get()
	defer c.Close()
	for _, name := range players {
		if err := c.Send("HGET", q.prefix+"u:"+name, "avatar"); err != nil {
			return nil, err
		}
	}
	art, err := redis.Strings(c.Do(""))
	if err != nil {
		return nil, err
	}
	portraits := make([]template.HTML, len(players))
	for i, name := range players {
		portraits[i] = avatar(name, art[i])
	}
	return portraits, nil
}

func (q *request) playMine(f url.Values) error {
	op, id := f.Get("op"), f.Get("id")
	size := 2
	if (q.r.URL.Path == "/miniere/poll") != (op == "poll" || op == "ready") {
		return missing()
	}
	switch op {
	case "join", "practice":
		if op == "join" && q.User == nil {
			return &problem{401, "Log in to play online."}
		}
		if op == "join" {
			switch f.Get("size") {
			case "", "2":
			case "4":
				size = 4
			case "8":
				size = 8
			default:
				return bad("Choose 2, 4 or 8 players.")
			}
			if f.Get("existing") == "1" {
				op = "join-open"
			}
		}
		ticket := f.Get("ticket")
		if _, ok := q.check(ticket, "miniere", q.CSRF, q.Now, 1800); !ok {
			return bad("Reload the game to start a new match.")
		}
		id = digest(ticket)
	case "ready", "cancel", "poll", "jump", "rope", "retreat", "fire", "leave", "dismiss":
		if len(id) > 64 {
			return bad("Invalid game.")
		}
	default:
		return missing()
	}
	var view *mineView
	var err error
	if op != "practice" {
		view, err = q.mineMatch(op, id, nil, 0, size)
		if err != nil {
			return err
		}
	}
	if op == "practice" || view.Status == "start" {
		var seed [4]byte
		if _, err := rand.Read(seed[:]); err != nil {
			return err
		}
		start := &mineRound{Board: miniere.New(binary.BigEndian.Uint32(seed[:]), op == "practice"), Ready: q.Now}
		if op == "ready" {
			size = view.Size
			start.Deadline = q.Now + mineTurnSeconds
		}
		view, err = q.mineMatch(op, id, start, 0, size)
		if err != nil {
			return err
		}
	}
	for view.Status == "play" {
		change, err := view.advance(op, f)
		if err != nil {
			return err
		}
		if !change {
			break
		}
		view, err = q.mineState("save", view.ID, view.mineRound, view.Rev)
		if err != nil {
			return err
		}
		if view.Status != "retry" {
			break
		}
		// A player reconnected during simulation. Redis explicitly
		// rejected the save before any effect. Re-evaluate that turn.
		view, err = q.mineState("poll", id, nil, 0)
		if err != nil {
			return err
		}
	}
	// Do not send an entire board and replay with every idle heartbeat.
	if op == "poll" && view.Status == "play" && id == view.ID && f.Get("rev") == strconv.Itoa(view.Rev) {
		view.Status = "unchanged"
		view.mineRound = nil
	}
	if view.Status == "play" && view.Actor == view.Seat {
		view.Landings = view.Board.Landings()
	}
	// Older tabs index the weapon palette during replay. Give those tabs
	// the settled board when the move uses a slot they cannot draw.
	if view.Status == "play" && view.Last != nil && view.Last.Weapon == miniere.Teleport {
		if slots, _ := strconv.Atoi(f.Get("slots")); slots <= miniere.Teleport {
			view.Last = nil
		}
	}
	if view.Status == "play" && view.Size > 2 && (op == "ready" || f.Get("rev") == "-1" || f.Get("id") != view.ID) {
		// Portraits are cosmetic. A failed read must not undo a paid seat.
		view.Avatars, _ = q.minePortraits(view.Players)
	}
	if op == "poll" && id == "" && view.Status == "play" && view.Board.Turn > 0 {
		view.Original = miniere.OriginalTerrain(view.Board.Seed)
	}
	// A join or cancellation can change the list inside the cache's
	// one-second lifetime, including the lobby returned by Cancel itself.
	if op == "join" || op == "join-open" || (id != "" && view.Status == "lobby") {
		q.mineLobby.Lock()
		q.mineLobby.at = 0
		q.mineLobby.Unlock()
	}
	if view.Status == "lobby" {
		view.Ticket = q.issue("miniere", q.CSRF, q.Now)
		// Draw the correct choices on first paint, before any click.
		view.Queues = q.mineCounts(q.Now)
	}
	q.w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(q.w).Encode(view)
}
