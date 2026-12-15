// Package engine decides what the board shows and when. It owns the playlist
// cursor, the rotation timer, pause state and one-off "show now" overrides,
// and emits ShowEvents that every connected display replays in lockstep.
package engine

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/board"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

// Lead is how far in the future a transition is scheduled, so that every
// display on the LAN has received it before it starts.
const Lead = 300 * time.Millisecond

// ShowEvent is a complete, self-contained description of one transition.
// A display that knows the server clock can compute exactly what every tile
// looks like at any instant from this event alone.
type ShowEvent struct {
	Type   string   `json:"type"` // always "show"
	Seq    int64    `json:"seq"`
	ShowAt int64    `json:"showAt"` // unix ms, server clock
	Cols   int      `json:"cols"`
	Rows   int      `json:"rows"`
	From   []string `json:"from"`
	To     []string `json:"to"`
	// Optional resting tile colors (pictures): rows like To, where a palette
	// code means "solid color" and ' ' means "show the character".
	FromColors []string          `json:"fromColors,omitempty"`
	ToColors   []string          `json:"toColors,omitempty"`
	Colors     map[string]string `json:"colors,omitempty"` // code → #RRGGBB
	Tiles      []board.TileAnim  `json:"tiles"`
	Duration   int               `json:"duration"` // ms
	Tick       int               `json:"tick"`     // ms per scramble frame
	Settle     int               `json:"settle"`   // ms of settle wobble
	Palette    []string          `json:"palette"`  // scramble colors, indexed by TileAnim.Colors
	Accent     string            `json:"accent"`
	MessageID  string            `json:"messageId,omitempty"`
	Status
}

// Status is the playback state shown in admin and TV overlays.
type Status struct {
	Paused   bool   `json:"paused"`
	Index    int    `json:"index"` // position among enabled messages, -1 if none
	Count    int    `json:"count"` // enabled messages
	Override bool   `json:"override"`
	Label    string `json:"label"`
}

// StatusEvent is sent when playback state changes without a new transition.
type StatusEvent struct {
	Type string `json:"type"` // "status"
	Status
}

// FeedRenderer draws live data (weather, stocks) for playlist messages
// with a Feed. It is called with the engine's lock held, so it must not call
// back into the engine, and should not block on the network.
type FeedRenderer interface {
	Render(feed string, cols, rows int) (grid, colors []string)
}

// Engine is safe for concurrent use.
type Engine struct {
	// Feeds renders feed messages; set it before Start. If nil, feed
	// messages show their text.
	Feeds FeedRenderer

	store    *store.Store
	emit     func(any)
	idleText string
	timing   board.Timing

	mu       sync.Mutex
	rng      *rand.Rand
	cur      ShowEvent
	curID    string // id of the playlist message on screen ("" for override/idle)
	curText  string // msgKey of curID when shown, to detect edits
	history  []string
	paused   bool
	override bool
	accent   int
	timer    *time.Timer
	timerGen int
	now      func() time.Time
}

// New creates an engine. emit receives ShowEvent and StatusEvent values and
// must not block. idleText is shown when the playlist has nothing enabled.
func New(st *store.Store, emit func(any), idleText string) *Engine {
	e := &Engine{
		store:    st,
		emit:     emit,
		idleText: idleText,
		timing:   board.DefaultTiming,
		rng:      rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 0x9e3779b97f4a7c15)),
		now:      time.Now,
	}
	set := st.Snapshot().Settings
	e.cur = ShowEvent{Type: "show", Cols: set.Cols, Rows: set.Rows, From: board.Blank(set.Cols, set.Rows), To: board.Blank(set.Cols, set.Rows)}
	return e
}

// Start shows the first message and begins rotating.
func (e *Engine) Start() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.advanceLocked(+1, false)
}

// Stop cancels the rotation timer.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelTimerLocked()
}

// Current returns the most recent ShowEvent (for newly connected displays).
func (e *Engine) Current() ShowEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cur
}

// CurrentStatus returns the playback state.
func (e *Engine) CurrentStatus() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.statusLocked()
}

// Command applies a remote-control action: next, prev, pause, resume, toggle.
// Returns false for an unknown action.
func (e *Engine) Command(action string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch action {
	case "next":
		e.advanceLocked(+1, true)
	case "prev", "previous":
		e.advanceLocked(-1, true)
	case "pause":
		e.setPausedLocked(true)
	case "resume", "play":
		e.setPausedLocked(false)
	case "toggle", "playpause":
		e.setPausedLocked(!e.paused)
	default:
		return false
	}
	return true
}

// ShowText interrupts the playlist with an ad-hoc message for hold, then
// resumes rotation (unless paused).
func (e *Engine) ShowText(text string, align board.Align, hold time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	set := e.store.Snapshot().Settings
	res := board.Layout(board.ExpandTokens(text, e.now()), set.Cols, set.Rows, align)
	e.override = true
	e.showLocked(res.Lines, "", hold)
}

// ShowPicture interrupts the playlist with pixel art (rows of color codes)
// for hold (0 = until the next command), then resumes rotation.
func (e *Engine) ShowPicture(rows []string, hold time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	set := e.store.Snapshot().Settings
	e.override = true
	e.showGridLocked(board.Blank(set.Cols, set.Rows), board.FitPicture(rows, set.Cols, set.Rows), "", hold)
}

// ShowFeed interrupts the playlist with a live feed for hold, then resumes.
func (e *Engine) ShowFeed(feed string, hold time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.Feeds == nil {
		return
	}
	set := e.store.Snapshot().Settings
	grid, colors := e.Feeds.Render(feed, set.Cols, set.Rows)
	e.override = true
	e.showGridLocked(grid, colors, "", hold)
}

// Reload reacts to settings or playlist edits: if what is on screen is no
// longer valid (resized board, edited or removed message), it is re-shown.
func (e *Engine) Reload() {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := e.store.Snapshot()
	set := d.Settings
	resized := set.Cols != e.cur.Cols || set.Rows != e.cur.Rows
	if e.override && !resized {
		e.emitStatusLocked()
		return
	}
	stale := resized || e.curID == ""
	if !stale {
		stale = true
		for _, m := range d.Messages {
			if m.ID == e.curID && m.Enabled {
				stale = msgKey(m) != e.curText
			}
		}
	}
	if !stale {
		e.emitStatusLocked()
		return
	}
	e.override = false
	if i := e.indexOfLocked(d.Messages, e.curID); i >= 0 && d.Messages[i].Enabled {
		e.showMessageLocked(d, i)
		return
	}
	e.advanceLocked(+1, false)
}

// --- internals (all called with e.mu held) ---

func (e *Engine) enabled(msgs []store.Message) []int {
	var out []int
	for i, m := range msgs {
		if m.Enabled {
			out = append(out, i)
		}
	}
	return out
}

func (e *Engine) indexOfLocked(msgs []store.Message, id string) int {
	for i, m := range msgs {
		if m.ID == id && id != "" {
			return i
		}
	}
	return -1
}

func (e *Engine) transitioningLocked() bool {
	return e.now().UnixMilli() < e.cur.ShowAt+int64(e.cur.Duration)
}

// advanceLocked moves dir steps through the enabled playlist. If manual and a
// transition is still running, the move is queued until it has settled, the
// way a mechanical board can't be interrupted mid-flip.
func (e *Engine) advanceLocked(dir int, manual bool) {
	if manual && e.transitioningLocked() {
		wait := time.Duration(e.cur.ShowAt+int64(e.cur.Duration)-e.now().UnixMilli()) * time.Millisecond
		e.scheduleLocked(wait, func() { e.advanceLocked(dir, false) })
		return
	}
	d := e.store.Snapshot()
	en := e.enabled(d.Messages)
	e.override = false
	if len(en) == 0 {
		e.curID = ""
		res := board.Layout(e.idleText, d.Settings.Cols, d.Settings.Rows, board.AlignCenter)
		e.showLocked(res.Lines, "", 0)
		return
	}
	cur := e.indexOfLocked(d.Messages, e.curID)
	var next int
	switch {
	case d.Settings.Shuffle && dir < 0 && len(e.history) > 1:
		e.history = e.history[:len(e.history)-1] // drop current
		prevID := e.history[len(e.history)-1]
		e.history = e.history[:len(e.history)-1] // re-pushed by showMessageLocked
		next = e.indexOfLocked(d.Messages, prevID)
		if next < 0 || !d.Messages[next].Enabled {
			next = en[0]
		}
	case d.Settings.Shuffle && len(en) > 1:
		for {
			next = en[e.rng.IntN(len(en))]
			if next != cur {
				break
			}
		}
	default:
		pos := -1
		for p, i := range en {
			if i == cur {
				pos = p
			}
		}
		if pos < 0 {
			// Current message vanished: continue from the nearest one after it.
			pos = -1
			for p, i := range en {
				if i <= cur {
					pos = p
				}
			}
			if dir < 0 {
				pos++
			}
		}
		next = en[((pos+dir)%len(en)+len(en))%len(en)]
	}
	e.showMessageLocked(d, next)
}

func (e *Engine) showMessageLocked(d store.Data, i int) {
	m := d.Messages[i]
	hold := m.Hold
	if hold <= 0 {
		hold = d.Settings.DefaultHold
	}
	e.curID, e.curText = m.ID, msgKey(m)
	e.history = append(e.history, m.ID)
	if len(e.history) > 100 {
		e.history = e.history[len(e.history)-100:]
	}
	if m.Feed != "" && e.Feeds != nil {
		grid, colors := e.Feeds.Render(m.Feed, d.Settings.Cols, d.Settings.Rows)
		e.showGridLocked(grid, colors, m.ID, time.Duration(hold)*time.Second)
		return
	}
	if len(m.Picture) > 0 {
		e.showGridLocked(board.Blank(d.Settings.Cols, d.Settings.Rows), board.FitPicture(m.Picture, d.Settings.Cols, d.Settings.Rows), m.ID, time.Duration(hold)*time.Second)
		return
	}
	res := board.Layout(board.ExpandTokens(m.Text, e.now()), d.Settings.Cols, d.Settings.Rows, m.Align)
	e.showLocked(res.Lines, m.ID, time.Duration(hold)*time.Second)
}

// showLocked starts a transition to grid. hold > 0 schedules the next advance
// that long after the transition settles; hold == 0 means stay indefinitely.
func (e *Engine) showLocked(grid []string, id string, hold time.Duration) {
	e.showGridLocked(grid, nil, id, hold)
}

// showGridLocked is showLocked with an optional color grid (pictures).
func (e *Engine) showGridLocked(grid, colors []string, id string, hold time.Duration) {
	set := e.store.Snapshot().Settings
	if id == "" {
		e.curID, e.curText = "", ""
	}
	from, fromColors := e.cur.To, e.cur.ToColors
	if e.cur.Cols != set.Cols || e.cur.Rows != set.Rows {
		from, fromColors = board.Blank(set.Cols, set.Rows), nil
	}
	if !board.HasColor(colors) {
		colors = nil
	}
	// If the previous transition hasn't finished, start from its target: the
	// displays snap unfinished tiles, which only happens on overrides/edits.
	plan := board.PlanTransition(from, grid, set.Cols, len(set.ScrambleColors), e.timing, e.rng, fromColors, colors)
	showAt := e.now().Add(Lead).UnixMilli()
	accent := ""
	if len(plan.Tiles) > 0 || e.cur.Accent == "" {
		e.accent++
		accent = set.AccentColors[e.accent%len(set.AccentColors)]
	} else {
		accent = e.cur.Accent
	}
	e.cur = ShowEvent{
		Type:       "show",
		Seq:        e.cur.Seq + 1,
		ShowAt:     showAt,
		Cols:       set.Cols,
		Rows:       set.Rows,
		From:       from,
		To:         grid,
		FromColors: fromColors,
		ToColors:   colors,
		Tiles:      plan.Tiles,
		Duration:   plan.Duration,
		Tick:       e.timing.Tick,
		Settle:     e.timing.Settle,
		Palette:    set.ScrambleColors,
		Accent:     accent,
		MessageID:  id,
	}
	if fromColors != nil || colors != nil {
		e.cur.Colors = board.PaletteMap()
	}
	e.cur.Status = e.statusLocked()
	if e.cur.Tiles == nil {
		e.cur.Tiles = []board.TileAnim{}
	}
	e.emit(e.cur)
	e.cancelTimerLocked()
	if hold > 0 && (!e.paused || e.override) {
		wait := time.Duration(showAt-e.now().UnixMilli()+int64(plan.Duration))*time.Millisecond + hold
		e.scheduleLocked(wait, func() { e.advanceLocked(+1, false) })
	}
}

func (e *Engine) setPausedLocked(p bool) {
	if e.paused == p {
		return
	}
	e.paused = p
	if p {
		if !e.override {
			e.cancelTimerLocked()
		}
	} else if e.timer == nil {
		// Resume: hold the current message one more default period.
		d := e.store.Snapshot()
		hold := time.Duration(d.Settings.DefaultHold) * time.Second
		e.scheduleLocked(hold, func() { e.advanceLocked(+1, false) })
	}
	e.emitStatusLocked()
}

func (e *Engine) statusLocked() Status {
	d := e.store.Snapshot()
	en := e.enabled(d.Messages)
	st := Status{Paused: e.paused, Index: -1, Count: len(en), Override: e.override}
	cur := e.indexOfLocked(d.Messages, e.curID)
	for p, i := range en {
		if i == cur {
			st.Index = p
		}
	}
	switch {
	case e.override:
		st.Label = "LIVE"
	case st.Index >= 0:
		st.Label = itoa(st.Index+1) + " / " + itoa(st.Count)
	default:
		st.Label = "-"
	}
	return st
}

func (e *Engine) emitStatusLocked() {
	st := e.statusLocked()
	e.cur.Status = st
	e.emit(StatusEvent{Type: "status", Status: st})
}

func (e *Engine) scheduleLocked(d time.Duration, f func()) {
	e.cancelTimerLocked()
	e.timerGen++
	gen := e.timerGen
	e.timer = time.AfterFunc(d, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if gen != e.timerGen {
			return // superseded
		}
		e.timer = nil
		f()
	})
}

func (e *Engine) cancelTimerLocked() {
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.timerGen++
}

func msgKey(m store.Message) string {
	return m.Text + "\x00" + string(m.Align) + "\x00" + strings.Join(m.Picture, "/") + "\x00" + m.Feed
}

func itoa(i int) string { return strconv.Itoa(i) }
