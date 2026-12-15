package feeds

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/board"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

// Quote is one stock's latest price.
type Quote struct {
	Symbol    string  `json:"symbol"`
	Price     float64 `json:"price"`
	Change    float64 `json:"change"`    // vs previous close
	ChangePct float64 `json:"changePct"` // percent vs previous close
	Error     string  `json:"error,omitempty"`
}

type stocksState struct {
	quotes  []Quote
	updated time.Time
	fetched time.Time
	err     string
}

func (s *Service) stocksFetched() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stocks.fetched
}

func (s *Service) hasStocks() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.stocks.quotes {
		if q.Error == "" {
			return true
		}
	}
	return false
}

func (s *Service) fetchStocks(ctx context.Context, ss store.StockSettings) {
	s.mu.Lock()
	s.stocks.fetched = time.Now()
	s.mu.Unlock()
	key := s.StocksKey()
	if key == "" {
		s.mu.Lock()
		s.stocks.err = "add a Finnhub API key to show stock prices"
		s.mu.Unlock()
		return
	}
	var quotes []Quote
	var firstErr error
	for _, sym := range ss.Symbols {
		q, err := s.quote(ctx, sym, key)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			q = Quote{Symbol: sym, Error: err.Error()}
		}
		quotes = append(quotes, q)
		if ctx.Err() != nil {
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stocks.quotes = quotes
	s.stocks.err = ""
	if firstErr != nil {
		s.stocks.err = firstErr.Error()
	}
	s.stocks.updated = time.Now()
}

func (s *Service) quote(ctx context.Context, sym, key string) (Quote, error) {
	base := s.FinnhubURL
	if base == "" {
		base = "https://finnhub.io/api/v1/quote"
	}
	var r struct {
		C  float64 `json:"c"`  // current price
		D  float64 `json:"d"`  // change
		DP float64 `json:"dp"` // percent change
	}
	// The key goes in a header, not the URL, so it never lands in a log.
	err := s.getJSON(ctx, base+"?"+url.Values{"symbol": {sym}}.Encode(), http.Header{"X-Finnhub-Token": {key}}, &r)
	if err != nil {
		return Quote{}, fmt.Errorf("%s: %w", sym, err)
	}
	if r.C == 0 { // Finnhub answers unknown symbols with zeros
		return Quote{}, errors.New(sym + ": unknown symbol")
	}
	return Quote{Symbol: sym, Price: r.C, Change: r.D, ChangePct: r.DP}, nil
}

// renderStocks shows one page of quotes, one per row, with the change
// painted green or red:
//
//	AAPL      227.48 +1.2%
//	MSFT      415.10 -0.4%
//
// When there are more symbols than rows, each call shows the next page.
func (s *Service) renderStocks(cols, rows int) (grid, colors []string) {
	s.mu.Lock()
	quotes := s.stocks.quotes
	errMsg := s.stocks.err
	page := s.stockPage
	s.stockPage++
	s.mu.Unlock()

	if len(quotes) == 0 {
		msg := "STOCKS\nLOADING..."
		switch {
		case len(s.Settings().Stocks.Symbols) == 0:
			msg = "STOCKS\nADD TICKERS IN\nTHE ADMIN PAGE"
		case s.StocksKey() == "":
			msg = "STOCKS\nADD A FINNHUB KEY\nIN THE ADMIN PAGE"
		case errMsg != "":
			msg = "STOCKS\nUNAVAILABLE"
		}
		return board.Layout(msg, cols, rows, board.AlignCenter).Lines, nil
	}
	pages := (len(quotes) + rows - 1) / rows
	start := (page % pages) * rows
	shown := quotes[start:min(start+rows, len(quotes))]

	grid = board.Blank(cols, rows)
	colors = board.Blank(cols, rows)
	top := (rows - len(shown)) / 2
	for i, q := range shown {
		line, col := quoteLine(q, cols)
		grid[top+i] = line
		colors[top+i] = col
	}
	return grid, colors
}

// quoteLine formats a quote to exactly cols characters plus its color row.
func quoteLine(q Quote, cols int) (line, colors string) {
	sym := board.Normalize(q.Symbol)
	if q.Error != "" {
		return fit(sym, "N/A", cols), strings.Repeat(" ", cols)
	}
	price := fmt.Sprintf("%.2f", q.Price)
	if q.Price >= 10000 {
		price = fmt.Sprintf("%.0f", q.Price)
	}
	chg := fmt.Sprintf("%+.1f%%", q.ChangePct)
	right := price + " " + chg
	if len(sym)+1+len(right) > cols { // narrow board: drop the price
		right = chg
	}
	line = fit(sym, right, cols)
	code := byte('G')
	if q.ChangePct < 0 {
		code = 'R'
	} else if q.ChangePct == 0 {
		code = 'A'
	}
	c := []byte(strings.Repeat(" ", cols))
	for i := cols - len(chg); i < cols; i++ {
		if i >= 0 {
			c[i] = code
		}
	}
	return line, string(c)
}

// fit puts left at the start and right at the end of a cols-wide line.
func fit(left, right string, cols int) string {
	if len(right) > cols {
		right = right[len(right)-cols:]
	}
	room := cols - len(right) - 1
	if room < 0 {
		room = 0
	}
	if len(left) > room {
		left = left[:room]
	}
	return left + strings.Repeat(" ", cols-len(left)-len(right)) + right
}

// Render draws feed for a cols x rows board. colors is nil when no tile is colored.
func (s *Service) Render(feed string, cols, rows int) (grid, colors []string) {
	switch feed {
	case Weather:
		return s.renderWeather(cols, rows), nil
	case Stocks:
		return s.renderStocks(cols, rows)
	}
	return board.Blank(cols, rows), nil
}

// Preview renders feed without advancing the stocks page.
func (s *Service) Preview(feed string, cols, rows int) (grid, colors []string) {
	s.mu.Lock()
	page := s.stockPage
	s.mu.Unlock()
	grid, colors = s.Render(feed, cols, rows)
	s.mu.Lock()
	s.stockPage = page
	s.mu.Unlock()
	return grid, colors
}
