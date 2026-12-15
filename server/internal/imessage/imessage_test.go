package imessage

import (
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

// attributedBody builds a minimal typedstream blob like Messages writes.
func attributedBody(s string) []byte {
	b := []byte("\x04\x0bstreamtyped\x81\xe8\x03\x84\x01@\x84\x84\x84\x12NSAttributedString\x00\x84\x84\x08NSObject\x00\x85\x92\x84\x84\x84\x08NSString\x01\x94\x84\x01+")
	if len(s) < 0x80 {
		b = append(b, byte(len(s)))
	} else {
		b = append(b, 0x81, byte(len(s)), byte(len(s)>>8))
	}
	b = append(b, s...)
	return append(b, "\x86\x84\x02iI\x01"...)
}

func TestDecodeAttributedBody(t *testing.T) {
	if got := DecodeAttributedBody(attributedBody("Dinner's ready!")); got != "Dinner's ready!" {
		t.Fatalf("%q", got)
	}
	long := strings.Repeat("x", 300)
	if got := DecodeAttributedBody(attributedBody(long)); got != long {
		t.Fatalf("long: %d", len(got))
	}
	if DecodeAttributedBody([]byte("garbage")) != "" || DecodeAttributedBody(nil) != "" {
		t.Fatal("expected empty")
	}
}

func TestAllowedAndAccept(t *testing.T) {
	list := []string{"(555) 123-4567", "Me@iCloud.com"}
	if !Allowed(list, "+15551234567") || !Allowed(list, "me@icloud.com") || Allowed(list, "+15559999999") || Allowed(nil, "+15551234567") {
		t.Fatal("allowlist")
	}
	set := store.IMessageSettings{AllowedSenders: list, Prefix: "Board:"}
	if got, ok := Accept(set, "+15551234567", "board: Dinner ￼"); !ok || got != "Dinner" {
		t.Fatalf("%q %v", got, ok)
	}
	if _, ok := Accept(set, "+15551234567", "hi honey"); ok {
		t.Fatal("prefix should be required")
	}
	set.Prefix = ""
	if _, ok := Accept(set, "+15551234567", "￼"); ok {
		t.Fatal("attachment-only should be ignored")
	}
}

func TestWatcherReadsNewMessages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`PRAGMA journal_mode=WAL`,
		`CREATE TABLE handle (ROWID INTEGER PRIMARY KEY, id TEXT)`,
		`CREATE TABLE message (ROWID INTEGER PRIMARY KEY, text TEXT, attributedBody BLOB, handle_id INTEGER, date INTEGER, is_from_me INTEGER, item_type INTEGER, associated_message_type INTEGER)`,
		`INSERT INTO handle VALUES (1, '+15551234567'), (2, 'stranger@example.com')`,
		`INSERT INTO message VALUES (1, 'old message', NULL, 1, 0, 0, 0, 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	set := store.IMessageSettings{Enabled: true, AllowedSenders: []string{"555-123-4567"}}
	var mu sync.Mutex
	var got []string
	w := &Watcher{DBPath: path, Settings: func() store.IMessageSettings { return set }, OnMessage: func(m Message) {
		mu.Lock()
		got = append(got, m.Sender+": "+m.Text)
		mu.Unlock()
	}}
	if err := w.pollOnce(); err != nil { // opens, skips existing history
		t.Fatal(err)
	}
	ins := `INSERT INTO message (text, attributedBody, handle_id, date, is_from_me, item_type, associated_message_type) VALUES (?, ?, ?, ?, ?, ?, ?)`
	db.Exec(ins, "Hello board", nil, 1, 700000000000000000, 0, 0, 0)
	db.Exec(ins, nil, attributedBody("From attributedBody"), 1, 0, 0, 0, 0)
	db.Exec(ins, "not allowed", nil, 2, 0, 0, 0, 0)
	db.Exec(ins, "my own reply", nil, 1, 0, 1, 0, 0)
	db.Exec(ins, "Loved “Hello board”", nil, 1, 0, 0, 0, 2000) // tapback
	if err := w.pollOnce(); err != nil {
		t.Fatal(err)
	}
	want := []string{"+15551234567: Hello board", "+15551234567: From attributedBody"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
	st := w.Status()
	if st.Ignored != 1 || st.Last == nil || st.Last.Text != "From attributedBody" {
		t.Fatalf("%+v", st)
	}
	if w.pollOnce(); len(got) != 2 {
		t.Fatal("re-delivered messages")
	}
}

func TestMissingDB(t *testing.T) {
	w := &Watcher{DBPath: filepath.Join(t.TempDir(), "nope.db"), Settings: func() store.IMessageSettings { return store.IMessageSettings{Enabled: true} }}
	if err := w.pollOnce(); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal(err)
	}
}
