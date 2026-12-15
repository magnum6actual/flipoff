package feeds

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

type fake struct {
	srv      *httptest.Server
	forecast string // last forecast query
	token    string // last Finnhub token header
	quoteURL string
}

func newFake(t *testing.T) *fake {
	f := &fake{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") != "Springfield" {
			io.WriteString(w, `{}`) // Open-Meteo omits "results" when nothing matches
			return
		}
		io.WriteString(w, `{"results":[
		  {"name":"Springfield","latitude":39.8,"longitude":-89.64,"country_code":"US","country":"United States","admin1":"Illinois"},
		  {"name":"Springfield","latitude":42.1,"longitude":-72.59,"country_code":"US","country":"United States","admin1":"Massachusetts"}]}`)
	})
	mux.HandleFunc("/v1/forecast", func(w http.ResponseWriter, r *http.Request) {
		f.forecast = r.URL.RawQuery
		io.WriteString(w, `{"latitude":42.1,"longitude":-72.59,
		  "current":{"time":"2026-12-11T09:00","interval":900,"temperature_2m":38.6,"relative_humidity_2m":71,"weather_code":2,"wind_speed_10m":9.4,"is_day":1},
		  "daily":{"time":["2026-12-11"],"temperature_2m_max":[44.2],"temperature_2m_min":[30.9]}}`)
	})
	mux.HandleFunc("/api/v1/quote", func(w http.ResponseWriter, r *http.Request) {
		f.token, f.quoteURL = r.Header.Get("X-Finnhub-Token"), r.URL.String()
		switch r.URL.Query().Get("symbol") {
		case "AAPL":
			io.WriteString(w, `{"c":227.48,"d":2.71,"dp":1.2057,"h":228,"l":224,"o":225,"pc":224.77,"t":1765400000}`)
		case "MSFT":
			io.WriteString(w, `{"c":415.1,"d":-1.66,"dp":-0.3983,"h":418,"l":414,"o":417,"pc":416.76,"t":1765400000}`)
		default:
			io.WriteString(w, `{"c":0,"d":null,"dp":null,"h":0,"l":0,"o":0,"pc":0,"t":0}`)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func newService(t *testing.T, f *fake, set *store.Settings) *Service {
	return &Service{
		Settings:      func() store.Settings { return *set },
		StocksKeyFile: filepath.Join(t.TempDir(), "finnhub-key"),
		WeatherURL:    f.srv.URL + "/v1/forecast",
		GeocodeURL:    f.srv.URL + "/v1/search",
		FinnhubURL:    f.srv.URL + "/api/v1/quote",
	}
}

func settings() store.Settings {
	s := store.DefaultSettings()
	if err := s.Validate(); err != nil {
		panic(err)
	}
	return s
}

func TestWeather(t *testing.T) {
	f := newFake(t)
	set := settings()
	set.Weather.Location = "Springfield, MA"
	s := newService(t, f, &set)
	if got := strings.Join(s.renderWeather(22, 5), "|"); !strings.Contains(got, "LOADING") {
		t.Fatalf("before fetch: %q", got)
	}
	s.tick(context.Background(), time.Now())
	if !strings.Contains(f.forecast, "latitude=42.1") || !strings.Contains(f.forecast, "temperature_unit=fahrenheit") {
		t.Fatalf("forecast query %q", f.forecast)
	}
	want := []string{
		"     SPRINGFIELD      ",
		"  39F PARTLY CLOUDY   ",
		"   HIGH 44F LOW 31F   ",
		"  WIND 9 MPH HUM 71%  ",
		"                      ",
	}
	got := s.renderWeather(22, 5)
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
	if st := s.Status().Weather; st.Place != "Springfield, Massachusetts, United States" || st.Error != "" {
		t.Fatalf("%+v", st)
	}
	// Short boards drop the least important lines instead of wrapping.
	if got := s.renderWeather(22, 2); !strings.Contains(got[1], "39F PARTLY CLOUDY") {
		t.Fatalf("%q", got)
	}

	// Metric, and a place that doesn't exist.
	set.Weather.Units = "metric"
	set.Weather.Location = "Nowhere, XX"
	s.Refresh()
	s.tick(context.Background(), time.Now())
	if st := s.Status().Weather; !strings.Contains(st.Error, "couldn't find") {
		t.Fatalf("%+v", st)
	}
	if got := strings.Join(s.renderWeather(22, 5), "|"); !strings.Contains(got, "UNAVAILABLE") {
		t.Fatalf("another place's weather still shown: %q", got)
	}
}

func TestGeocodeLatLon(t *testing.T) {
	s := &Service{}
	p, err := s.geocode(context.Background(), "37.80, -122.27")
	if err != nil || p.Lat != 37.8 || p.Lon != -122.27 {
		t.Fatal(p, err)
	}
}

func TestStocks(t *testing.T) {
	f := newFake(t)
	set := settings()
	set.Stocks.Symbols = []string{"AAPL", "MSFT", "NOPE"}
	s := newService(t, f, &set)

	s.tick(context.Background(), time.Now())
	if g, _ := s.renderStocks(22, 5); !strings.Contains(strings.Join(g, "|"), "FINNHUB KEY") {
		t.Fatalf("no key: %q", g)
	}
	if err := s.SaveStocksKey("abc123"); err != nil || !s.HasSavedStocksKey() {
		t.Fatal(err)
	}
	s.tick(context.Background(), time.Now())
	if f.token != "abc123" || strings.Contains(f.quoteURL, "abc123") {
		t.Fatalf("token %q url %q: the key must go in a header only", f.token, f.quoteURL)
	}
	grid, colors := s.renderStocks(22, 5)
	wantGrid := []string{
		"                      ",
		"AAPL      227.48 +1.2%",
		"MSFT      415.10 -0.4%",
		"NOPE               N/A",
		"                      ",
	}
	wantColors := []string{
		"                      ",
		"                 GGGGG",
		"                 RRRRR",
		"                      ",
		"                      ",
	}
	if strings.Join(grid, "|") != strings.Join(wantGrid, "|") || strings.Join(colors, "|") != strings.Join(wantColors, "|") {
		t.Fatalf("got\n%s\n%s", strings.Join(grid, "\n"), strings.Join(colors, "\n"))
	}
	st := s.Status().Stocks
	if !strings.Contains(st.Error, "NOPE: unknown symbol") || len(st.Quotes) != 3 || !st.KeySaved {
		t.Fatalf("%+v", st)
	}

	// More tickers than rows: successive showings page through them.
	g1, _ := s.renderStocks(22, 2)
	g2, _ := s.renderStocks(22, 2)
	if !strings.HasPrefix(g1[0], "AAPL") || !strings.HasPrefix(g2[0], "NOPE") {
		t.Fatalf("%q %q", g1, g2)
	}
	// Narrow boards drop the price.
	if l, _ := quoteLine(Quote{Symbol: "AAPL", Price: 227.48, ChangePct: 1.2}, 12); l != "AAPL   +1.2%" {
		t.Fatalf("%q", l)
	}
}

func TestIntervals(t *testing.T) {
	f := newFake(t)
	set := settings()
	set.Weather.Location = "Springfield, IL"
	set.Weather.EveryMinutes = 15
	s := newService(t, f, &set)
	var shown []string
	s.OnInterval = func(feed string) { shown = append(shown, feed) }
	t0 := time.Now()
	s.tick(context.Background(), t0)
	s.tick(context.Background(), t0.Add(14*time.Minute))
	if len(shown) != 0 {
		t.Fatal(shown)
	}
	s.tick(context.Background(), t0.Add(15*time.Minute))
	s.tick(context.Background(), t0.Add(16*time.Minute))
	if len(shown) != 1 || shown[0] != Weather {
		t.Fatal(shown)
	}
}
