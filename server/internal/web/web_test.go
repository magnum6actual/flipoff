package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/coder/websocket"

	"github.com/cardboardbox-io/clatterbox/server/internal/artist"
	"github.com/cardboardbox-io/clatterbox/server/internal/engine"
	"github.com/cardboardbox-io/clatterbox/server/internal/feeds"
	"github.com/cardboardbox-io/clatterbox/server/internal/hub"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

func newServer(t *testing.T, password string) (*httptest.Server, *engine.Engine) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := func() hub.ServerInfo {
		return hub.ServerInfo{ID: st.Snapshot().ServerID, Name: st.Snapshot().Settings.Name, Protocol: 1}
	}
	h := hub.New(info)
	e := engine.New(st, h.Broadcast, "IDLE")
	h.Engine = e
	e.Start()
	t.Cleanup(e.Stop)
	s := &Server{Store: st, Engine: e, Hub: h, Info: info, Password: password}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, e
}

func do(t *testing.T, method, url, body string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	var buf bytes.Buffer
	buf.ReadFrom(res.Body)
	json.Unmarshal(buf.Bytes(), &out)
	return res, out
}

func TestAPI(t *testing.T) {
	ts, e := newServer(t, "")
	res, st := do(t, "GET", ts.URL+"/api/state", "")
	if res.StatusCode != 200 || st["settings"] == nil || len(st["messages"].([]any)) == 0 {
		t.Fatalf("%d %v", res.StatusCode, st)
	}
	res, _ = do(t, "PUT", ts.URL+"/api/messages", `[{"text":"hello","enabled":true}]`)
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	if got := strings.TrimSpace(strings.Join(e.Current().To, "")); got != "HELLO" {
		t.Fatalf("board shows %q", got)
	}
	res, _ = do(t, "PUT", ts.URL+"/api/settings", `{"cols":10,"rows":2}`)
	if res.StatusCode != 200 || e.Current().Cols != 10 {
		t.Fatal(res.Status)
	}
	res, body := do(t, "PUT", ts.URL+"/api/settings", `{"cols":1000}`)
	if res.StatusCode != 400 || !strings.Contains(body["error"].(string), "cols") {
		t.Fatal(res.Status, body)
	}
	res, _ = do(t, "POST", ts.URL+"/api/show", `{"text":"dinner","seconds":5}`)
	if res.StatusCode != 200 || !e.CurrentStatus().Override {
		t.Fatal(res.Status)
	}
	res, _ = do(t, "POST", ts.URL+"/api/control", `{"action":"pause"}`)
	if res.StatusCode != 200 || !e.CurrentStatus().Paused {
		t.Fatal(res.Status)
	}
	res, _ = do(t, "POST", ts.URL+"/api/control", `{"action":"explode"}`)
	if res.StatusCode != 400 {
		t.Fatal(res.Status)
	}
	res, body = do(t, "POST", ts.URL+"/api/preview", `{"text":"a b c","align":"left"}`)
	if res.StatusCode != 200 || body["lines"].([]any)[0] != "A B C     " {
		t.Fatal(body)
	}
	// Cross-site form posts are refused.
	req, _ := http.NewRequest("POST", ts.URL+"/api/control", strings.NewReader(`action=next`))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r2, _ := http.DefaultClient.Do(req)
	if r2.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatal(r2.Status)
	}
}

func TestPassword(t *testing.T) {
	ts, _ := newServer(t, "s3cret")
	res, _ := do(t, "GET", ts.URL+"/api/state", "")
	if res.StatusCode != 401 {
		t.Fatal(res.Status)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/api/state", nil)
	req.SetBasicAuth("", "s3cret")
	r2, _ := http.DefaultClient.Do(req)
	if r2.StatusCode != 200 {
		t.Fatal(r2.Status)
	}
	// Displays don't need the password.
	if r3, _ := http.Get(ts.URL + "/display"); r3.StatusCode != 200 {
		t.Fatal(r3.Status)
	}
}

func TestWebSocket(t *testing.T) {
	ts, e := newServer(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	read := func() map[string]any {
		_, raw, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.Unmarshal(raw, &m)
		return m
	}
	if m := read(); m["type"] != "welcome" {
		t.Fatal(m)
	}
	show := read()
	if show["type"] != "show" || len(show["to"].([]any)) != 5 {
		t.Fatal(show)
	}
	send := func(s string) {
		if err := c.Write(ctx, websocket.MessageText, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"type":"hello","id":"tv-1","name":"Living Room","platform":"tvOS","role":"display"}`)
	send(`{"type":"ping","t0":42}`)
	if m := read(); m["type"] != "pong" || m["t0"].(float64) != 42 || m["server"].(float64) < 1e12 {
		t.Fatal(m)
	}
	send(`{"type":"command","action":"pause"}`)
	if m := read(); m["type"] != "status" || m["paused"] != true {
		t.Fatal(m)
	}
	if !e.CurrentStatus().Paused {
		t.Fatal("not paused")
	}
}

func TestPictureAPI(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := func() hub.ServerInfo { return hub.ServerInfo{ID: "x", Name: "x", Protocol: 1} }
	h := hub.New(info)
	e := engine.New(st, h.Broadcast, "IDLE")
	h.Engine = e
	e.Start()
	t.Cleanup(e.Stop)

	var auth string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization") + r.Header.Get("X-Api-Key")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"m","stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1},"content":[{"type":"text","text":"{\"title\":\"Sun\",\"rows\":[\"YY\"]}"}]}`)
	}))
	t.Cleanup(fake.Close)
	keyFile := filepath.Join(t.TempDir(), "anthropic-key")
	art := &artist.Artist{KeyFile: keyFile, Options: []option.RequestOption{option.WithBaseURL(fake.URL), option.WithMaxRetries(0)}}
	ts := httptest.NewServer((&Server{Store: st, Engine: e, Hub: h, Info: info, Artist: art}).Handler())
	t.Cleanup(ts.Close)

	res, body := do(t, "PUT", ts.URL+"/api/ai-key", `{"key":"sk-ant-secret"}`)
	if res.StatusCode != 200 || body["keySaved"] != true {
		t.Fatal(res.Status, body)
	}
	_, state := do(t, "GET", ts.URL+"/api/state", "")
	raw, _ := json.Marshal(state)
	if strings.Contains(string(raw), "sk-ant-secret") || state["ai"].(map[string]any)["keySaved"] != true {
		t.Fatalf("state leaks or lacks key status: %s", raw)
	}

	res, body = do(t, "POST", ts.URL+"/api/picture", `{"description":"a sun"}`)
	if res.StatusCode != 200 || body["title"] != "Sun" || !strings.Contains(auth, "sk-ant-secret") {
		t.Fatal(res.Status, body, auth)
	}
	rows := body["rows"].([]any)
	set := st.Snapshot().Settings
	if len(rows) != set.Rows || len(rows[0].(string)) != set.Cols || !strings.HasPrefix(rows[0].(string), "YY") {
		t.Fatalf("rows %v", rows)
	}
	res, _ = do(t, "POST", ts.URL+"/api/picture", `{"description":""}`)
	if res.StatusCode != 400 {
		t.Fatal(res.Status)
	}

	res, _ = do(t, "POST", ts.URL+"/api/show", `{"picture":["RG","BW"],"seconds":5}`)
	cur := e.Current()
	if res.StatusCode != 200 || cur.ToColors == nil || cur.Colors["R"] == "" {
		t.Fatalf("%s %+v", res.Status, cur)
	}

	res, body = do(t, "PUT", ts.URL+"/api/ai-key", `{"key":""}`)
	if res.StatusCode != 200 || body["keySaved"] != false {
		t.Fatal(res.Status, body)
	}
}

func TestFeedAPI(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info := func() hub.ServerInfo { return hub.ServerInfo{ID: "x", Name: "x", Protocol: 1} }
	h := hub.New(info)
	e := engine.New(st, h.Broadcast, "IDLE")
	fd := &feeds.Service{
		Settings:      func() store.Settings { return st.Snapshot().Settings },
		StocksKeyFile: filepath.Join(t.TempDir(), "finnhub-key"),
	}
	e.Feeds = fd
	h.Engine = e
	e.Start()
	t.Cleanup(e.Stop)
	ts := httptest.NewServer((&Server{Store: st, Engine: e, Hub: h, Info: info, Feeds: fd}).Handler())
	t.Cleanup(ts.Close)

	res, body := do(t, "PUT", ts.URL+"/api/settings", `{"weather":{"location":"Oakland, CA","units":"metric","everyMinutes":30},"stocks":{"symbols":["aapl"," msft",""]}}`)
	if res.StatusCode != 200 {
		t.Fatal(res.Status, body)
	}
	set := st.Snapshot().Settings
	if set.Weather.Units != "metric" || set.Weather.Seconds != 20 || strings.Join(set.Stocks.Symbols, ",") != "AAPL,MSFT" {
		t.Fatalf("%+v", set)
	}
	res, body = do(t, "PUT", ts.URL+"/api/settings", `{"stocks":{"symbols":["NOT A TICKER"]}}`)
	if res.StatusCode != 400 {
		t.Fatal(res.Status, body)
	}

	res, body = do(t, "POST", ts.URL+"/api/preview", `{"feed":"stocks"}`)
	if res.StatusCode != 200 || !strings.Contains(strings.Join(toStrings(body["lines"]), "|"), "FINNHUB KEY") {
		t.Fatal(res.Status, body)
	}
	res, body = do(t, "PUT", ts.URL+"/api/stocks-key", `{"key":"secret-finnhub"}`)
	if res.StatusCode != 200 || body["keySaved"] != true {
		t.Fatal(res.Status, body)
	}
	_, state := do(t, "GET", ts.URL+"/api/state", "")
	raw, _ := json.Marshal(state)
	if strings.Contains(string(raw), "secret-finnhub") || state["feeds"] == nil {
		t.Fatalf("state leaks or lacks feeds: %s", raw)
	}

	res, _ = do(t, "POST", ts.URL+"/api/feed", `{"feed":"weather","seconds":5}`)
	if res.StatusCode != 200 || !e.CurrentStatus().Override {
		t.Fatal(res.Status)
	}
	res, _ = do(t, "POST", ts.URL+"/api/feed", `{"feed":"horoscope"}`)
	if res.StatusCode != 400 {
		t.Fatal(res.Status)
	}
	res, _ = do(t, "PUT", ts.URL+"/api/messages", `[{"text":"Weather","enabled":true,"feed":"weather"},{"text":"x","enabled":true,"feed":"bogus"}]`)
	if res.StatusCode != 400 {
		t.Fatal(res.Status)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
