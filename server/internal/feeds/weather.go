package feeds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/board"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

// Place is a resolved location.
type Place struct {
	Name    string  `json:"name"`
	Admin1  string  `json:"admin1"`
	Country string  `json:"country"`
	CC      string  `json:"country_code"`
	Lat     float64 `json:"latitude"`
	Lon     float64 `json:"longitude"`
}

// Label is "Oakland, California, United States".
func (p Place) Label() string {
	parts := []string{p.Name}
	for _, x := range []string{p.Admin1, p.Country} {
		if x != "" && x != p.Name {
			parts = append(parts, x)
		}
	}
	return strings.Join(parts, ", ")
}

type weatherData struct {
	Current struct {
		Temp     float64 `json:"temperature_2m"`
		Humidity float64 `json:"relative_humidity_2m"`
		Code     int     `json:"weather_code"`
		Wind     float64 `json:"wind_speed_10m"`
		IsDay    int     `json:"is_day"`
	} `json:"current"`
	Daily struct {
		Max []float64 `json:"temperature_2m_max"`
		Min []float64 `json:"temperature_2m_min"`
	} `json:"daily"`
	units string // "F" or "C"
	wind  string // "MPH" or "KMH"
}

func (w *weatherData) summary() string {
	return fmt.Sprintf("%d%s %s", round(w.Current.Temp), w.units, strings.ToLower(condition(w.Current.Code, w.Current.IsDay == 1)))
}

type weatherState struct {
	locKey  string // settings the cached place/data belong to
	place   Place
	data    *weatherData
	updated time.Time
	fetched time.Time // last attempt
	err     string
}

func (s *Service) weatherFetched() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.weather.fetched
}

func (s *Service) hasWeather() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.weather.data != nil
}

func (s *Service) fetchWeather(ctx context.Context, ws store.WeatherSettings) {
	key := ws.Location + "|" + ws.Units
	s.mu.Lock()
	s.weather.fetched = time.Now()
	place, havePlace := s.weather.place, s.weather.locKey != "" && strings.HasPrefix(s.weather.locKey, ws.Location+"|")
	s.mu.Unlock()

	var err error
	if !havePlace {
		place, err = s.geocode(ctx, ws.Location)
	}
	var data *weatherData
	if err == nil {
		data, err = s.forecast(ctx, place, ws.Units)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.weather.err = err.Error()
		if s.weather.locKey != key { // don't show another place's weather
			s.weather.data = nil
		}
		return
	}
	s.weather = weatherState{locKey: key, place: place, data: data, updated: time.Now(), fetched: s.weather.fetched}
}

// geocode resolves "Oakland, CA", "Paris, France" or "37.80, -122.27".
func (s *Service) geocode(ctx context.Context, loc string) (Place, error) {
	if lat, lon, ok := parseLatLon(loc); ok {
		return Place{Name: strings.TrimSpace(loc), Lat: lat, Lon: lon}, nil
	}
	parts := strings.Split(loc, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	base := s.GeocodeURL
	if base == "" {
		base = "https://geocoding-api.open-meteo.com/v1/search"
	}
	q := url.Values{"name": {parts[0]}, "count": {"10"}, "language": {"en"}, "format": {"json"}}
	var res struct {
		Results []Place `json:"results"`
	}
	if err := s.getJSON(ctx, base+"?"+q.Encode(), nil, &res); err != nil {
		return Place{}, fmt.Errorf("looking up %q: %w", loc, err)
	}
	for _, p := range res.Results {
		if matchesQualifiers(p, parts[1:]) {
			return p, nil
		}
	}
	return Place{}, fmt.Errorf("couldn't find a place called %q; try \"City, State\" or \"City, Country\"", loc)
}

func matchesQualifiers(p Place, quals []string) bool {
	for _, q := range quals {
		if q == "" {
			continue
		}
		q = strings.ToLower(q)
		admin, country := strings.ToLower(p.Admin1), strings.ToLower(p.Country)
		ok := strings.EqualFold(q, p.CC) || strings.HasPrefix(admin, q) || strings.HasPrefix(country, q) ||
			strings.EqualFold(usStates[strings.ToUpper(q)], p.Admin1) ||
			(q == "usa" || q == "us") && p.CC == "US" || q == "uk" && p.CC == "GB"
		if !ok {
			return false
		}
	}
	return true
}

func parseLatLon(s string) (float64, float64, bool) {
	a, b, ok := strings.Cut(s, ",")
	if !ok {
		return 0, 0, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if err1 != nil || err2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return 0, 0, false
	}
	return lat, lon, true
}

func (s *Service) forecast(ctx context.Context, p Place, units string) (*weatherData, error) {
	base := s.WeatherURL
	if base == "" {
		base = "https://api.open-meteo.com/v1/forecast"
	}
	q := url.Values{
		"latitude":      {strconv.FormatFloat(p.Lat, 'f', 4, 64)},
		"longitude":     {strconv.FormatFloat(p.Lon, 'f', 4, 64)},
		"current":       {"temperature_2m,relative_humidity_2m,weather_code,wind_speed_10m,is_day"},
		"daily":         {"temperature_2m_max,temperature_2m_min"},
		"timezone":      {"auto"},
		"forecast_days": {"1"},
	}
	d := &weatherData{units: "C", wind: "KMH"}
	if units != "metric" {
		q.Set("temperature_unit", "fahrenheit")
		q.Set("wind_speed_unit", "mph")
		d.units, d.wind = "F", "MPH"
	}
	if err := s.getJSON(ctx, base+"?"+q.Encode(), nil, d); err != nil {
		return nil, fmt.Errorf("weather: %w", err)
	}
	return d, nil
}

// renderWeather lays the cached weather out on the board, e.g.
//
//	OAKLAND
//	62F PARTLY CLOUDY
//	HIGH 68F LOW 54F
//	WIND 9 MPH HUM 70%
func (s *Service) renderWeather(cols, rows int) []string {
	s.mu.Lock()
	w := s.weather
	s.mu.Unlock()
	if w.data == nil {
		msg := "WEATHER\nLOADING..."
		switch {
		case s.Settings().Weather.Location == "":
			msg = "WEATHER\nSET A LOCATION\nIN THE ADMIN PAGE"
		case w.err != "":
			msg = "WEATHER\nUNAVAILABLE"
		}
		return board.Layout(msg, cols, rows, board.AlignCenter).Lines
	}
	d := w.data
	cond := condition(d.Current.Code, d.Current.IsDay == 1)
	lines := []string{
		w.place.Name,
		fmt.Sprintf("%d%s %s", round(d.Current.Temp), d.units, cond),
	}
	if len(d.Daily.Max) > 0 && len(d.Daily.Min) > 0 {
		lines = append(lines, fmt.Sprintf("HIGH %d%s LOW %d%s", round(d.Daily.Max[0]), d.units, round(d.Daily.Min[0]), d.units))
	}
	lines = append(lines, fmt.Sprintf("WIND %d %s HUM %d%%", round(d.Current.Wind), d.wind, round(d.Current.Humidity)))
	// Drop the least important lines rather than wrapping them off the board.
	for len(lines) > rows {
		lines = lines[:len(lines)-1]
	}
	for i, l := range lines {
		l = board.Normalize(l) // ASCII from here on, so byte slicing is safe
		lines[i] = l
		if len(l) > cols { // a long place name or condition: shorten, don't wrap
			lines[i] = l[:cols]
		}
	}
	return board.Layout(strings.Join(lines, "\n"), cols, rows, board.AlignCenter).Lines
}

func round(f float64) int { return int(math.Round(f)) }

// condition names a WMO weather interpretation code, as used by Open-Meteo.
func condition(code int, day bool) string {
	switch code {
	case 0:
		if day {
			return "SUNNY"
		}
		return "CLEAR"
	case 1:
		return "MOSTLY CLEAR"
	case 2:
		return "PARTLY CLOUDY"
	case 3:
		return "CLOUDY"
	case 45, 48:
		return "FOG"
	case 51, 53, 55:
		return "DRIZZLE"
	case 56, 57, 66, 67:
		return "FREEZING RAIN"
	case 61:
		return "LIGHT RAIN"
	case 63:
		return "RAIN"
	case 65:
		return "HEAVY RAIN"
	case 71:
		return "LIGHT SNOW"
	case 73, 77:
		return "SNOW"
	case 75:
		return "HEAVY SNOW"
	case 80, 81:
		return "SHOWERS"
	case 82:
		return "HEAVY SHOWERS"
	case 85, 86:
		return "SNOW SHOWERS"
	case 95:
		return "THUNDERSTORMS"
	case 96, 99:
		return "HAIL STORMS"
	}
	return "-"
}

func (s *Service) getJSON(ctx context.Context, u string, hdr http.Header, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	for k, vs := range hdr {
		req.Header[k] = vs
	}
	req.Header.Set("User-Agent", "flipboardd")
	res, err := s.client().Do(req)
	if err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), u, redact(u)))
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return fmt.Errorf("access denied (HTTP %d): check the API key", res.StatusCode)
	}
	if res.StatusCode == 429 {
		return errors.New("rate limited; will retry")
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(v)
}

// redact hides query strings in error messages (they can hold a key).
func redact(u string) string {
	if i := strings.IndexByte(u, '?'); i >= 0 {
		return u[:i]
	}
	return u
}

var usStates = map[string]string{
	"AL": "Alabama", "AK": "Alaska", "AZ": "Arizona", "AR": "Arkansas", "CA": "California",
	"CO": "Colorado", "CT": "Connecticut", "DE": "Delaware", "FL": "Florida", "GA": "Georgia",
	"HI": "Hawaii", "ID": "Idaho", "IL": "Illinois", "IN": "Indiana", "IA": "Iowa",
	"KS": "Kansas", "KY": "Kentucky", "LA": "Louisiana", "ME": "Maine", "MD": "Maryland",
	"MA": "Massachusetts", "MI": "Michigan", "MN": "Minnesota", "MS": "Mississippi", "MO": "Missouri",
	"MT": "Montana", "NE": "Nebraska", "NV": "Nevada", "NH": "New Hampshire", "NJ": "New Jersey",
	"NM": "New Mexico", "NY": "New York", "NC": "North Carolina", "ND": "North Dakota", "OH": "Ohio",
	"OK": "Oklahoma", "OR": "Oregon", "PA": "Pennsylvania", "RI": "Rhode Island", "SC": "South Carolina",
	"SD": "South Dakota", "TN": "Tennessee", "TX": "Texas", "UT": "Utah", "VT": "Vermont",
	"VA": "Virginia", "WA": "Washington", "WV": "West Virginia", "WI": "Wisconsin", "WY": "Wyoming",
	"DC": "District of Columbia",
}
