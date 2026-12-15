package engine

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/board"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

type recorder struct {
	mu     sync.Mutex
	events []any
}

func (r *recorder) emit(v any) { r.mu.Lock(); r.events = append(r.events, v); r.mu.Unlock() }

func (r *recorder) shows() []ShowEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []ShowEvent
	for _, e := range r.events {
		if s, ok := e.(ShowEvent); ok {
			out = append(out, s)
		}
	}
	return out
}

func newTestEngine(t *testing.T, texts ...string) (*Engine, *recorder, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := st.Snapshot().Settings
	set.Cols, set.Rows, set.DefaultHold = 6, 1, 1
	if _, err := st.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	var msgs []store.Message
	for _, tx := range texts {
		msgs = append(msgs, store.Message{Text: tx, Enabled: true})
	}
	if _, err := st.SetMessages(msgs); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	e := New(st, rec.emit, "IDLE")
	e.timing = board.Timing{Stagger: 1, Tick: 1, MinSteps: 2, MaxSteps: 2, Settle: 1}
	t.Cleanup(e.Stop)
	return e, rec, st
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func lastTo(r *recorder) string {
	s := r.shows()
	if len(s) == 0 {
		return ""
	}
	return strings.TrimSpace(s[len(s)-1].To[0])
}

func TestStartAndCommands(t *testing.T) {
	e, rec, _ := newTestEngine(t, "one", "two", "three")
	e.Start()
	if lastTo(rec) != "ONE" {
		t.Fatalf("got %q", lastTo(rec))
	}
	ev := rec.shows()[0]
	if ev.Seq != 1 || ev.Label != "1 / 3" || ev.ShowAt <= time.Now().UnixMilli() {
		t.Fatalf("%+v", ev)
	}
	// Next while transitioning is queued until the transition settles.
	e.Command("next")
	if lastTo(rec) != "ONE" {
		t.Fatal("next should be queued")
	}
	waitFor(t, func() bool { return lastTo(rec) == "TWO" })
	waitFor(t, func() bool { return !e.transitioningLocked() })
	e.Command("prev")
	waitFor(t, func() bool { return lastTo(rec) == "ONE" })
	waitFor(t, func() bool { return !e.transitioningLocked() })
	e.Command("prev") // wraps
	waitFor(t, func() bool { return lastTo(rec) == "THREE" })
}

func TestAutoRotateAndPause(t *testing.T) {
	e, rec, _ := newTestEngine(t, "one", "two")
	e.Start()
	waitFor(t, func() bool { return lastTo(rec) == "TWO" }) // ~1.3s hold
	e.Command("pause")
	n := len(rec.shows())
	time.Sleep(1600 * time.Millisecond)
	if len(rec.shows()) != n {
		t.Fatal("rotated while paused")
	}
	if !e.CurrentStatus().Paused {
		t.Fatal("not paused")
	}
	e.Command("toggle")
	waitFor(t, func() bool { return lastTo(rec) == "ONE" })
}

func TestOverrideAndReload(t *testing.T) {
	e, rec, st := newTestEngine(t, "one", "two")
	e.Start()
	e.ShowText("hey", board.AlignCenter, 300*time.Millisecond)
	if lastTo(rec) != "HEY" || !rec.shows()[1].Override || rec.shows()[1].Label != "LIVE" {
		t.Fatalf("%+v", rec.shows())
	}
	waitFor(t, func() bool { return lastTo(rec) == "ONE" || lastTo(rec) == "TWO" })

	// Editing the on-screen message re-shows it immediately.
	d := st.Snapshot()
	cur := e.Current().MessageID
	for i := range d.Messages {
		if d.Messages[i].ID == cur {
			d.Messages[i].Text = "edited"
		}
	}
	st.SetMessages(d.Messages)
	e.Reload()
	if lastTo(rec) != "EDITED" {
		t.Fatalf("got %q", lastTo(rec))
	}

	// Disabling everything shows the idle screen.
	for i := range d.Messages {
		d.Messages[i].Enabled = false
	}
	st.SetMessages(d.Messages)
	e.Reload()
	if lastTo(rec) != "IDLE" {
		t.Fatalf("got %q", lastTo(rec))
	}
}

func TestResizeStartsFromBlank(t *testing.T) {
	e, rec, st := newTestEngine(t, "one")
	e.Start()
	set := st.Snapshot().Settings
	set.Cols, set.Rows = 8, 2
	st.SetSettings(set)
	e.Reload()
	ev := rec.shows()[len(rec.shows())-1]
	if ev.Cols != 8 || len(ev.From) != 2 || strings.TrimSpace(strings.Join(ev.From, "")) != "" || len(ev.To[0]) != 8 {
		t.Fatalf("%+v", ev)
	}
}

func TestPictures(t *testing.T) {
	e, rec, st := newTestEngine(t, "one")
	e.Start()
	e.ShowPicture([]string{"RGB"}, 0)
	ev := rec.shows()[len(rec.shows())-1]
	if ev.ToColors[0] != " RGB  " || ev.Colors["R"] == "" || len(ev.Tiles) != 3 || !ev.Override {
		t.Fatalf("%+v", ev)
	}
	// A playlist picture, then back to text: colors are cleared and animate away.
	d := st.Snapshot()
	d.Messages = append(d.Messages, store.Message{Text: "flag", Enabled: true, Picture: []string{"bw"}})
	st.SetMessages(d.Messages)
	waitFor(t, func() bool { return !e.transitioningLocked() })
	e.Command("next")
	waitFor(t, func() bool {
		return rec.shows()[len(rec.shows())-1].ToColors != nil && rec.shows()[len(rec.shows())-1].MessageID != ""
	})
	ev = rec.shows()[len(rec.shows())-1]
	if ev.ToColors[0] != "  BW  " || len(ev.Tiles) != 3 {
		t.Fatalf("%+v", ev)
	}
	waitFor(t, func() bool { return !e.transitioningLocked() })
	e.Command("next")
	waitFor(t, func() bool { return lastTo(rec) == "ONE" })
	ev = rec.shows()[len(rec.shows())-1]
	if ev.ToColors != nil || ev.FromColors[0] != "  BW  " || len(ev.Tiles) < 2 {
		t.Fatalf("%+v", ev)
	}
}

type stubFeeds struct{ calls int }

func (s *stubFeeds) Render(feed string, cols, rows int) ([]string, []string) {
	s.calls++
	grid := board.Layout(feed[:3], cols, rows, board.AlignCenter).Lines
	colors := board.Blank(cols, rows)
	colors[0] = "G" + colors[0][1:]
	return grid, colors
}

func TestFeeds(t *testing.T) {
	e, rec, st := newTestEngine(t, "one")
	f := &stubFeeds{}
	e.Feeds = f
	d := st.Snapshot()
	d.Messages = []store.Message{{Text: "Weather", Enabled: true, Feed: "weather"}}
	st.SetMessages(d.Messages)
	e.Start()
	ev := rec.shows()[len(rec.shows())-1]
	if lastTo(rec) != "WEA" || ev.ToColors[0][0] != 'G' || f.calls != 1 || ev.MessageID == "" {
		t.Fatalf("%+v", ev)
	}
	e.ShowFeed("stocks", 0)
	if lastTo(rec) != "STO" || !e.CurrentStatus().Override {
		t.Fatal(lastTo(rec))
	}
}
