// Package feeds keeps live data for the board: the local weather (Open-Meteo,
// no key needed) and stock quotes (Finnhub, free API key). Data is fetched in
// the background and cached, so rendering a feed never waits on the network.
package feeds

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

// Names of the feeds a playlist message can show.
const (
	Weather = "weather"
	Stocks  = "stocks"
)

// Refresh intervals. Open-Meteo updates hourly-ish; Finnhub's free tier
// allows 60 calls a minute, and we make one per symbol.
const (
	WeatherEvery = 10 * time.Minute
	StocksEvery  = 5 * time.Minute
)

// Service fetches and caches feed data. Set the fields, then call Run.
type Service struct {
	Settings func() store.Settings
	// StocksKeyFile holds the Finnhub key saved from the admin page.
	StocksKeyFile string
	// OnInterval is called when a feed's "every N minutes" interval comes
	// round and there is data to show.
	OnInterval func(feed string)

	Client     *http.Client
	WeatherURL string // default https://api.open-meteo.com/v1/forecast
	GeocodeURL string // default https://geocoding-api.open-meteo.com/v1/search
	FinnhubURL string // default https://finnhub.io/api/v1/quote

	mu        sync.Mutex
	weather   weatherState
	stocks    stocksState
	stockPage int
	lastShown map[string]time.Time
	kick      chan struct{}
}

func (s *Service) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// Refresh asks Run to fetch now (e.g. after settings change).
func (s *Service) Refresh() {
	s.mu.Lock()
	s.weather.fetched, s.stocks.fetched = time.Time{}, time.Time{}
	k := s.kickChan()
	s.mu.Unlock()
	select {
	case k <- struct{}{}:
	default:
	}
}

func (s *Service) kickChan() chan struct{} {
	if s.kick == nil {
		s.kick = make(chan struct{}, 1)
	}
	return s.kick
}

// Run fetches data while ctx is alive.
func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	kick := s.kickChan()
	s.mu.Unlock()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		s.tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
	}
}

func (s *Service) tick(ctx context.Context, now time.Time) {
	set := s.Settings()
	if s.weatherWanted(set) && now.Sub(s.weatherFetched()) >= WeatherEvery {
		s.fetchWeather(ctx, set.Weather)
	}
	if s.stocksWanted(set) && now.Sub(s.stocksFetched()) >= StocksEvery {
		s.fetchStocks(ctx, set.Stocks)
	}
	s.intervals(set, now)
}

// A feed is fetched once it's configured, so "show now" has data ready.
func (s *Service) weatherWanted(set store.Settings) bool { return set.Weather.Location != "" }

func (s *Service) stocksWanted(set store.Settings) bool { return len(set.Stocks.Symbols) > 0 }

func (s *Service) intervals(set store.Settings, now time.Time) {
	if s.OnInterval == nil {
		return
	}
	s.mu.Lock()
	if s.lastShown == nil { // first look: count intervals from now
		s.lastShown = map[string]time.Time{Weather: now, Stocks: now}
	}
	s.mu.Unlock()
	for _, f := range []struct {
		name  string
		every int
		ready bool
	}{
		{Weather, set.Weather.EveryMinutes, s.hasWeather()},
		{Stocks, set.Stocks.EveryMinutes, s.hasStocks()},
	} {
		if f.every <= 0 || !f.ready {
			continue
		}
		s.mu.Lock()
		due := now.Sub(s.lastShown[f.name]) >= time.Duration(f.every)*time.Minute
		if due {
			s.lastShown[f.name] = now
		}
		s.mu.Unlock()
		if due {
			s.OnInterval(f.name)
		}
	}
}

// --- Finnhub key ---

// StocksKey returns the saved key, or FINNHUB_API_KEY.
func (s *Service) StocksKey() string {
	if raw, err := os.ReadFile(s.StocksKeyFile); err == nil {
		if k := strings.TrimSpace(string(raw)); k != "" {
			return k
		}
	}
	return os.Getenv("FINNHUB_API_KEY")
}

// HasSavedStocksKey reports whether a key was saved from the admin page.
func (s *Service) HasSavedStocksKey() bool {
	st, err := os.Stat(s.StocksKeyFile)
	return err == nil && st.Size() > 0
}

// SaveStocksKey stores (or with "" removes) the Finnhub key.
func (s *Service) SaveStocksKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		if err := os.Remove(s.StocksKeyFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if len(key) > 200 || strings.ContainsAny(key, " \n\r\t") {
			return errors.New("that doesn't look like a Finnhub API key")
		}
		if err := os.MkdirAll(filepath.Dir(s.StocksKeyFile), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(s.StocksKeyFile, []byte(key), 0o600); err != nil {
			return err
		}
	}
	s.Refresh()
	return nil
}

// --- status for the admin page ---

// Status is what the admin page shows about each feed. It never contains keys.
type Status struct {
	Weather WeatherStatus `json:"weather"`
	Stocks  StocksStatus  `json:"stocks"`
}

type WeatherStatus struct {
	Place   string    `json:"place,omitempty"` // resolved location
	Summary string    `json:"summary,omitempty"`
	Updated time.Time `json:"updated,omitempty"`
	Error   string    `json:"error,omitempty"`
}

type StocksStatus struct {
	Quotes   []Quote   `json:"quotes,omitempty"`
	Updated  time.Time `json:"updated,omitempty"`
	Error    string    `json:"error,omitempty"`
	KeySaved bool      `json:"keySaved"`
	EnvKey   bool      `json:"envKey"`
}

// Status reports the cached state.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{}
	w := s.weather
	if w.data != nil {
		st.Weather.Place = w.place.Label()
		st.Weather.Summary = w.data.summary()
		st.Weather.Updated = w.updated
	}
	st.Weather.Error = w.err
	st.Stocks.Quotes = append([]Quote(nil), s.stocks.quotes...)
	st.Stocks.Updated = s.stocks.updated
	st.Stocks.Error = s.stocks.err
	st.Stocks.KeySaved = s.HasSavedStocksKey()
	st.Stocks.EnvKey = os.Getenv("FINNHUB_API_KEY") != ""
	return st
}
