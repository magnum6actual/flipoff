// Package store persists Flipboard settings and the message playlist as a JSON
// file in the server's data directory.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/cardboardbox-io/clatterbox/server/internal/board"
)

// Settings are the board-wide options editable from the admin page.
type Settings struct {
	Name           string   `json:"name"`           // shown on TVs and advertised on the network
	Cols           int      `json:"cols"`           // board width in tiles
	Rows           int      `json:"rows"`           // board height in tiles
	DefaultHold    int      `json:"defaultHold"`    // seconds a message stays after it settles
	Shuffle        bool     `json:"shuffle"`        // play enabled messages in random order
	ScrambleColors []string `json:"scrambleColors"` // flap colors flashed while scrambling
	AccentColors   []string `json:"accentColors"`   // side accent bars, rotated each message

	IMessage IMessageSettings `json:"imessage"`
	Weather  WeatherSettings  `json:"weather"`
	Stocks   StockSettings    `json:"stocks"`
}

// WeatherSettings configure the weather feed (Open-Meteo).
type WeatherSettings struct {
	Location     string `json:"location"`     // "Oakland, CA", "Paris, France" or "37.8, -122.27"
	Units        string `json:"units"`        // "imperial" (F, mph) or "metric" (C, km/h)
	EveryMinutes int    `json:"everyMinutes"` // interrupt the playlist this often; 0 = only as a playlist item
	Seconds      int    `json:"seconds"`      // how long an interruption stays up
}

// StockSettings configure the stocks feed (Finnhub).
type StockSettings struct {
	Symbols      []string `json:"symbols"` // e.g. AAPL, MSFT
	EveryMinutes int      `json:"everyMinutes"`
	Seconds      int      `json:"seconds"`
}

// IMessageSettings control putting incoming iMessages on the board (macOS).
type IMessageSettings struct {
	Enabled        bool     `json:"enabled"`
	AllowedSenders []string `json:"allowedSenders"` // phone numbers or Apple ID emails; empty allows nobody
	Prefix         string   `json:"prefix"`         // e.g. "board:"; only messages starting with it are shown. Empty shows all.
	Seconds        int      `json:"seconds"`        // how long a text stays up; 0 = until Next is pressed
}

// Message is one entry in the playlist.
type Message struct {
	ID      string      `json:"id"`
	Text    string      `json:"text"`    // free text; newlines force line breaks; supports {TIME} etc.
	Hold    int         `json:"hold"`    // seconds; 0 means Settings.DefaultHold
	Enabled bool        `json:"enabled"` // disabled messages are skipped
	Align   board.Align `json:"align"`
	// Picture, if set, is shown instead of Text: rows of color codes
	// (see board.Palette), '.' for an empty tile. Text then holds its description.
	Picture []string `json:"picture,omitempty"`
	// Feed, if set ("weather" or "stocks"), shows live data instead of Text.
	Feed string `json:"feed,omitempty"`
}

// Data is everything that is persisted.
type Data struct {
	ServerID string    `json:"serverId"`
	Settings Settings  `json:"settings"`
	Messages []Message `json:"messages"`
}

// DefaultSettings mirror the original web app.
func DefaultSettings() Settings {
	return Settings{
		Name:           "Clatterbox",
		Cols:           22,
		Rows:           5,
		DefaultHold:    6,
		ScrambleColors: []string{"#00AAFF", "#00FFCC", "#AA00FF", "#FF2D00", "#FFCC00", "#FFFFFF"},
		AccentColors:   []string{"#00FF7F", "#FF4D00", "#AA00FF", "#00AAFF", "#00FFCC"},
		IMessage:       IMessageSettings{Seconds: 300},
		Weather:        WeatherSettings{Units: "imperial", Seconds: 20},
		Stocks:         StockSettings{Symbols: []string{}, Seconds: 20},
	}
}

func defaultMessages() []Message {
	texts := []string{
		"God is in\nthe details .\n- Ludwig Mies",
		"Stay hungry\nstay foolish\n- Steve Jobs",
		"Good design is\ngood business\n- Thomas Watson",
		"Less is more\n\n- Mies van der Rohe",
		"Make it simple\nbut significant\n- Don Draper",
		"Have no fear of\nperfection\n- Salvador Dali",
		"{DAY}\n{DATE}\n{TIME}",
	}
	out := make([]Message, len(texts))
	for i, t := range texts {
		out[i] = Message{ID: NewID(), Text: t, Enabled: true, Align: board.AlignCenter}
	}
	return out
}

// NewID returns a short random identifier.
func NewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var colorRE = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Validate normalizes s in place and reports the first problem found.
func (s *Settings) Validate() error {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		s.Name = "Clatterbox"
	}
	if len(s.Name) > 63 {
		return errors.New("name must be at most 63 characters")
	}
	if s.Cols < board.MinCols || s.Cols > board.MaxCols {
		return fmt.Errorf("cols must be between %d and %d", board.MinCols, board.MaxCols)
	}
	if s.Rows < board.MinRows || s.Rows > board.MaxRows {
		return fmt.Errorf("rows must be between %d and %d", board.MinRows, board.MaxRows)
	}
	if s.DefaultHold < 1 || s.DefaultHold > 86400 {
		return errors.New("defaultHold must be between 1 and 86400 seconds")
	}
	if err := s.IMessage.validate(); err != nil {
		return err
	}
	if err := s.validateFeeds(); err != nil {
		return err
	}
	def := DefaultSettings()
	if len(s.ScrambleColors) == 0 {
		s.ScrambleColors = def.ScrambleColors
	}
	if len(s.AccentColors) == 0 {
		s.AccentColors = def.AccentColors
	}
	if len(s.ScrambleColors) > 10 || len(s.AccentColors) > 10 {
		return errors.New("at most 10 colors per palette")
	}
	for _, c := range append(append([]string{}, s.ScrambleColors...), s.AccentColors...) {
		if !colorRE.MatchString(c) {
			return fmt.Errorf("invalid color %q (use #RRGGBB)", c)
		}
	}
	return nil
}

func (m *IMessageSettings) validate() error {
	if m.Seconds < 0 || m.Seconds > 86400 {
		return errors.New("imessage seconds must be between 0 and 86400")
	}
	if len(m.Prefix) > 32 {
		return errors.New("imessage prefix must be at most 32 characters")
	}
	if len(m.AllowedSenders) > 50 {
		return errors.New("at most 50 allowed iMessage senders")
	}
	clean := []string{}
	for _, a := range m.AllowedSenders {
		if a = strings.TrimSpace(a); a != "" {
			if len(a) > 100 {
				return errors.New("allowed sender too long")
			}
			clean = append(clean, a)
		}
	}
	m.AllowedSenders = clean
	return nil
}

var symbolRE = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.:\-]{0,15}$`)

func (s *Settings) validateFeeds() error {
	w := &s.Weather
	w.Location = strings.TrimSpace(w.Location)
	if len(w.Location) > 100 {
		return errors.New("weather location too long")
	}
	switch w.Units {
	case "imperial", "metric":
	case "":
		w.Units = "imperial"
	default:
		return errors.New(`weather units must be "imperial" or "metric"`)
	}
	st := &s.Stocks
	clean := []string{}
	seen := map[string]bool{}
	for _, sym := range st.Symbols {
		sym = strings.ToUpper(strings.TrimSpace(sym))
		if sym == "" || seen[sym] {
			continue
		}
		if !symbolRE.MatchString(sym) {
			return fmt.Errorf("invalid ticker %q", sym)
		}
		seen[sym] = true
		clean = append(clean, sym)
	}
	if len(clean) > 20 {
		return errors.New("at most 20 tickers")
	}
	st.Symbols = clean
	for _, f := range []struct {
		name          string
		every, second *int
	}{{"weather", &w.EveryMinutes, &w.Seconds}, {"stocks", &st.EveryMinutes, &st.Seconds}} {
		if *f.every < 0 || *f.every > 1440 {
			return fmt.Errorf("%s: every must be between 0 and 1440 minutes", f.name)
		}
		if *f.second == 0 {
			*f.second = 20
		}
		if *f.second < 1 || *f.second > 3600 {
			return fmt.Errorf("%s: seconds must be between 1 and 3600", f.name)
		}
	}
	return nil
}

// ValidateMessages normalizes msgs in place.
func ValidateMessages(msgs []Message) error {
	if len(msgs) > 500 {
		return errors.New("at most 500 messages")
	}
	seen := map[string]bool{}
	for i := range msgs {
		m := &msgs[i]
		if m.ID == "" || seen[m.ID] {
			m.ID = NewID()
		}
		seen[m.ID] = true
		if len(m.Text) > 2000 {
			return fmt.Errorf("message %d is too long", i+1)
		}
		if m.Hold < 0 || m.Hold > 86400 {
			return fmt.Errorf("message %d: hold must be between 0 and 86400 seconds", i+1)
		}
		if len(m.Picture) > board.MaxRows {
			return fmt.Errorf("message %d: picture has too many rows", i+1)
		}
		for _, r := range m.Picture {
			if len(r) > board.MaxCols {
				return fmt.Errorf("message %d: picture row too long", i+1)
			}
		}
		if len(m.Picture) > 0 {
			m.Picture = board.NormalizePicture(m.Picture)
		}
		switch m.Feed {
		case "", "weather", "stocks":
		default:
			return fmt.Errorf("message %d: unknown feed %q", i+1, m.Feed)
		}
		if m.Feed != "" {
			m.Picture = nil
		}
		switch m.Align {
		case board.AlignCenter, board.AlignLeft, board.AlignRight:
		case "":
			m.Align = board.AlignCenter
		default:
			return fmt.Errorf("message %d: unknown align %q", i+1, m.Align)
		}
	}
	return nil
}

// Store is a concurrency-safe, file-backed Data.
type Store struct {
	mu   sync.RWMutex
	path string
	data Data
}

// Open loads (or creates) the store at dir/flipboard.json.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "flipboard.json")}
	raw, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.data = Data{ServerID: NewID(), Settings: DefaultSettings(), Messages: defaultMessages()}
		if host, err := os.Hostname(); err == nil && host != "" {
			s.data.Settings.Name = "Flipboard on " + strings.TrimSuffix(strings.Split(host, ".")[0], ".local")
		}
		return s, s.save()
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.path, err)
	}
	if s.data.ServerID == "" {
		s.data.ServerID = NewID()
	}
	if err := s.data.Settings.Validate(); err != nil {
		s.data.Settings = DefaultSettings()
	}
	if err := ValidateMessages(s.data.Messages); err != nil {
		return nil, err
	}
	return s, nil
}

// Snapshot returns a deep copy of the current data.
func (s *Store) Snapshot() Data {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := s.data
	d.Messages = append([]Message(nil), s.data.Messages...)
	d.Settings.ScrambleColors = append([]string(nil), s.data.Settings.ScrambleColors...)
	d.Settings.AccentColors = append([]string(nil), s.data.Settings.AccentColors...)
	d.Settings.IMessage.AllowedSenders = append([]string(nil), s.data.Settings.IMessage.AllowedSenders...)
	d.Settings.Stocks.Symbols = append([]string{}, s.data.Settings.Stocks.Symbols...)
	return d
}

// SetSettings validates and saves new settings.
func (s *Store) SetSettings(set Settings) (Settings, error) {
	if err := set.Validate(); err != nil {
		return set, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Settings = set
	return set, s.save()
}

// SetMessages validates and saves a new playlist.
func (s *Store) SetMessages(msgs []Message) ([]Message, error) {
	if msgs == nil {
		msgs = []Message{}
	}
	if err := ValidateMessages(msgs); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Messages = msgs
	return msgs, s.save()
}

// save writes atomically. Callers hold the lock (or own s exclusively).
func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
