// Package imessage puts incoming iMessages on the board. It watches the
// Messages database on the Mac (~/Library/Messages/chat.db) read-only and
// hands new texts from allowed senders to a callback.
//
// macOS requirements: Messages signed in to iMessage on the Mac mini, the
// user logged in (so Messages keeps receiving), and Full Disk Access for
// the flipboardd binary (chat.db is protected by macOS privacy controls).
package imessage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite" // pure Go SQLite, no cgo

	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

// Message is an accepted incoming text.
type Message struct {
	Sender string    `json:"sender"`
	Text   string    `json:"text"` // prefix removed
	At     time.Time `json:"at"`
}

// Status is shown on the admin page.
type Status struct {
	State   string   `json:"state"` // off, unsupported, error, watching
	Error   string   `json:"error,omitempty"`
	Last    *Message `json:"last,omitempty"`
	Ignored int      `json:"ignored"` // texts dropped since start (not allowed, no prefix)
}

// Watcher polls chat.db for new incoming messages.
type Watcher struct {
	DBPath    string
	Poll      time.Duration
	Settings  func() store.IMessageSettings
	OnMessage func(Message)

	mu     sync.Mutex
	status Status
	db     *sql.DB
	lastID int64
}

// DefaultDBPath is where Messages keeps its database.
func DefaultDBPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Messages", "chat.db")
}

// Status returns the current state.
func (w *Watcher) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.status
	if st.Last != nil {
		l := *st.Last
		st.Last = &l
	}
	return st
}

func (w *Watcher) setState(state, errText string) {
	w.mu.Lock()
	w.status.State, w.status.Error = state, errText
	w.mu.Unlock()
}

// Run polls until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) {
	poll := w.Poll
	if poll <= 0 {
		poll = 2 * time.Second
	}
	defer w.close()
	for {
		wait := poll
		switch {
		case !w.Settings().Enabled:
			w.close()
			w.setState("off", "")
		case w.DBPath == "" && runtime.GOOS != "darwin":
			w.setState("unsupported", "iMessage needs the server to run on a Mac")
		default:
			if err := w.pollOnce(); err != nil {
				w.close()
				w.setState("error", explain(err))
				wait = 10 * time.Second
			} else {
				w.setState("watching", "")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func explain(err error) string {
	msg := err.Error()
	if strings.Contains(msg, "authorization denied") || strings.Contains(msg, "unable to open") ||
		strings.Contains(msg, "operation not permitted") || errors.Is(err, os.ErrPermission) {
		return "Can't read the Messages database. Give flipboardd Full Disk Access in System Settings › Privacy & Security, then restart it. (" + msg + ")"
	}
	return msg
}

func (w *Watcher) close() {
	if w.db != nil {
		w.db.Close()
		w.db = nil
	}
}

func (w *Watcher) path() string {
	if w.DBPath != "" {
		return w.DBPath
	}
	return DefaultDBPath()
}

const newMessagesSQL = `
SELECT m.ROWID, COALESCE(m.text, ''), m.attributedBody, COALESCE(h.id, ''), COALESCE(m.date, 0)
FROM message m LEFT JOIN handle h ON m.handle_id = h.ROWID
WHERE m.ROWID > ? AND m.is_from_me = 0
  AND COALESCE(m.item_type, 0) = 0 AND COALESCE(m.associated_message_type, 0) = 0
ORDER BY m.ROWID LIMIT 100`

// pollOnce opens the database if needed and processes new messages. On the
// first successful open it starts from the newest message, so old texts
// never pop up on the board.
func (w *Watcher) pollOnce() error {
	if w.db == nil {
		p := w.path()
		if _, err := os.Stat(p); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s not found: is Messages set up on this Mac?", p)
			}
			return err
		}
		db, err := sql.Open("sqlite", "file:"+p+"?mode=ro&_pragma=busy_timeout(3000)")
		if err != nil {
			return err
		}
		db.SetMaxOpenConns(1)
		var maxID sql.NullInt64
		if err := db.QueryRow(`SELECT MAX(ROWID) FROM message`).Scan(&maxID); err != nil {
			db.Close()
			return err
		}
		w.db, w.lastID = db, maxID.Int64
		return nil
	}
	rows, err := w.db.Query(newMessagesSQL, w.lastID)
	if err != nil {
		return err
	}
	type row struct {
		id     int64
		text   string
		body   []byte
		sender string
		date   int64
	}
	var batch []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.text, &r.body, &r.sender, &r.date); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	set := w.Settings()
	for _, r := range batch {
		w.lastID = r.id
		text := r.text
		if strings.TrimSpace(text) == "" {
			text = DecodeAttributedBody(r.body) // newer macOS keeps the text only here
		}
		text, ok := Accept(set, r.sender, text)
		if !ok {
			w.mu.Lock()
			w.status.Ignored++
			w.mu.Unlock()
			continue
		}
		m := Message{Sender: r.sender, Text: text, At: appleTime(r.date)}
		w.mu.Lock()
		w.status.Last = &m
		w.mu.Unlock()
		if w.OnMessage != nil {
			w.OnMessage(m)
		}
	}
	return nil
}

// Accept applies the allowlist and prefix. It returns the text to show.
func Accept(set store.IMessageSettings, sender, text string) (string, bool) {
	if !Allowed(set.AllowedSenders, sender) {
		return "", false
	}
	text = strings.Map(func(r rune) rune {
		if r == '￼' || r == '�' { // attachment placeholders
			return -1
		}
		return r
	}, text)
	text = strings.TrimSpace(text)
	if p := strings.TrimSpace(set.Prefix); p != "" {
		if len(text) < len(p) || !strings.EqualFold(text[:len(p)], p) {
			return "", false
		}
		text = strings.TrimSpace(text[len(p):])
	}
	if text == "" {
		return "", false
	}
	return text, true
}

// Allowed reports whether sender (a handle id such as "+15551234567" or
// "name@icloud.com") matches an allowlist entry. Phone numbers match on
// their last 10 digits, so "(555) 123-4567" matches "+15551234567".
func Allowed(list []string, sender string) bool {
	s := normalize(sender)
	if s == "" {
		return false
	}
	for _, a := range list {
		if n := normalize(a); n != "" && n == s {
			return true
		}
	}
	return false
}

func normalize(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if strings.Contains(h, "@") {
		return h
	}
	var digits []rune
	for _, r := range h {
		if unicode.IsDigit(r) {
			digits = append(digits, r)
		}
	}
	if len(digits) < 3 {
		return ""
	}
	if len(digits) > 10 {
		digits = digits[len(digits)-10:]
	}
	return string(digits)
}

// appleTime converts Messages' timestamps (nanoseconds, or seconds on old
// macOS, since 2001-01-01 UTC).
func appleTime(v int64) time.Time {
	if v <= 0 {
		return time.Now()
	}
	epoch := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if v > 1e12 {
		return epoch.Add(time.Duration(v))
	}
	return epoch.Add(time.Duration(v) * time.Second)
}

// DecodeAttributedBody pulls the plain text out of the NSAttributedString
// "typedstream" blob Messages stores in message.attributedBody.
func DecodeAttributedBody(b []byte) string {
	i := strings.Index(string(b), "NSString")
	if i < 0 {
		return ""
	}
	b = b[i+len("NSString"):]
	// The string data follows a '+' type marker, then a length.
	j := strings.IndexByte(string(b), '+')
	if j < 0 || j+1 >= len(b) {
		return ""
	}
	b = b[j+1:]
	var n, skip int
	switch b[0] {
	case 0x81: // 16-bit little-endian length
		if len(b) < 3 {
			return ""
		}
		n, skip = int(b[1])|int(b[2])<<8, 3
	case 0x82: // 32-bit little-endian length
		if len(b) < 5 {
			return ""
		}
		n, skip = int(b[1])|int(b[2])<<8|int(b[3])<<16|int(b[4])<<24, 5
	default:
		n, skip = int(b[0]), 1
	}
	if n < 0 || skip+n > len(b) {
		return ""
	}
	return string(b[skip : skip+n])
}
