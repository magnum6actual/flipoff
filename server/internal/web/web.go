// Package web serves the admin page, the browser display, the JSON API and
// the display WebSocket.
//
// API (JSON; mutating requests must send Content-Type: application/json):
//
//	GET  /api/state      settings, playlist, playback status, connected displays
//	PUT  /api/settings   replace settings
//	PUT  /api/messages   replace the playlist
//	POST /api/show       {"text": "...", "seconds": 30, "align": "center"} show now,
//	                     or {"picture": ["..RR..", ...], "seconds": 30}
//	POST /api/picture    {"description": "a red heart"} draw a picture with Claude (not shown)
//	PUT  /api/ai-key     {"key": "sk-ant-..."} save the Anthropic API key ("" removes it); never read back
//	POST /api/feed       {"feed": "weather|stocks", "seconds": 20} show a live feed now
//	PUT  /api/stocks-key {"key": "..."} save the Finnhub API key ("" removes it); never read back
//	POST /api/control    {"action": "next|prev|pause|resume|toggle"}
//	POST /api/preview    {"text": "...", "align": "left"} lay out without showing
//	GET  /ws             display/admin WebSocket (see package hub)
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/artist"
	"github.com/cardboardbox-io/clatterbox/server/internal/board"
	"github.com/cardboardbox-io/clatterbox/server/internal/engine"
	"github.com/cardboardbox-io/clatterbox/server/internal/feeds"
	"github.com/cardboardbox-io/clatterbox/server/internal/hub"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

//go:embed static
var staticFS embed.FS

// Server wires HTTP to the store, engine and hub.
type Server struct {
	Store    *store.Store
	Engine   *engine.Engine
	Hub      *hub.Hub
	Info     func() hub.ServerInfo
	Password string // optional; protects the admin page and API with HTTP basic auth

	// OnSettings is called after settings are saved (e.g. to re-advertise
	// under a new name).
	OnSettings func(store.Settings)

	// IMessage reports the iMessage watcher's status for the admin page.
	IMessage func() any

	// Artist draws pictures from descriptions; nil disables the feature.
	Artist *artist.Artist

	// Feeds provides weather and stock data; nil disables them.
	Feeds *feeds.Service
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	static, _ := fs.Sub(staticFS, "static")
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.Handle("GET /ws", s.Hub)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /display", page(static, "display.html"))
	mux.HandleFunc("GET /{$}", s.auth(page(static, "admin.html")))

	mux.HandleFunc("GET /api/state", s.auth(s.getState))
	mux.HandleFunc("PUT /api/settings", s.auth(s.json(s.putSettings)))
	mux.HandleFunc("PUT /api/messages", s.auth(s.json(s.putMessages)))
	mux.HandleFunc("POST /api/show", s.auth(s.json(s.postShow)))
	mux.HandleFunc("POST /api/control", s.auth(s.json(s.postControl)))
	mux.HandleFunc("POST /api/preview", s.auth(s.json(s.postPreview)))
	mux.HandleFunc("POST /api/picture", s.auth(s.json(s.postPicture)))
	mux.HandleFunc("PUT /api/ai-key", s.auth(s.json(s.putAIKey)))
	mux.HandleFunc("POST /api/feed", s.auth(s.json(s.postFeed)))
	mux.HandleFunc("PUT /api/stocks-key", s.auth(s.json(s.putStocksKey)))
	return securityHeaders(mux)
}

func page(static fs.FS, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := fs.ReadFile(static, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(raw)
	}
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Password != "" {
			_, pw, ok := r.BasicAuth()
			if !ok || subtle.ConstantTimeCompare([]byte(pw), []byte(s.Password)) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="Flipboard", charset="UTF-8"`)
				writeErr(w, http.StatusUnauthorized, errors.New("password required"))
				return
			}
		}
		h(w, r)
	}
}

// json guards mutating endpoints against cross-site requests: browsers can't
// send a cross-origin application/json body without a CORS preflight, which
// this server never approves. A mismatched Origin is rejected outright.
func (s *Server) json(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mt != "application/json" {
			writeErr(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			if u, err := url.Parse(o); err != nil || !strings.EqualFold(u.Host, r.Host) {
				writeErr(w, http.StatusForbidden, errors.New("cross-origin request refused"))
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		h(w, r)
	}
}

func decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return errors.New("invalid JSON: " + err.Error())
	}
	return nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	d := s.Store.Snapshot()
	writeJSON(w, map[string]any{
		"server":   s.Info(),
		"settings": d.Settings,
		"messages": d.Messages,
		"status":   s.Engine.CurrentStatus(),
		"board":    s.Engine.Current().To,
		"clients":  s.Hub.Clients(),
		"imessage": s.imessageStatus(),
		"ai":       s.aiStatus(),
		"palette":  board.PaletteMap(),
		"feeds":    s.feedStatus(),
	})
}

func (s *Server) feedStatus() any {
	if s.Feeds == nil {
		return nil
	}
	return s.Feeds.Status()
}

func (s *Server) aiStatus() any {
	if s.Artist == nil {
		return nil
	}
	return map[string]any{
		"model":    artist.Model,
		"keySaved": s.Artist.HasSavedKey(),
		"envKey":   artist.EnvKey(),
	}
}

func (s *Server) imessageStatus() any {
	if s.IMessage == nil {
		return nil
	}
	return s.IMessage()
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	set := s.Store.Snapshot().Settings
	if err := decode(r, &set); err != nil { // fields omitted by the client keep their value
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	set, err := s.Store.SetSettings(set)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.Engine.Reload()
	s.Hub.Rewelcome()
	if s.Feeds != nil {
		s.Feeds.Refresh()
	}
	if s.OnSettings != nil {
		s.OnSettings(set)
	}
	writeJSON(w, set)
}

func (s *Server) putMessages(w http.ResponseWriter, r *http.Request) {
	var msgs []store.Message
	if err := decode(r, &msgs); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	msgs, err := s.Store.SetMessages(msgs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.Engine.Reload()
	if s.Feeds != nil {
		s.Feeds.Refresh()
	}
	writeJSON(w, msgs)
}

type showReq struct {
	Text    string      `json:"text"`
	Picture []string    `json:"picture"`
	Seconds int         `json:"seconds"`
	Align   board.Align `json:"align"`
}

func (s *Server) postShow(w http.ResponseWriter, r *http.Request) {
	var req showReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(req.Text) > 2000 {
		writeErr(w, http.StatusBadRequest, errors.New("text too long"))
		return
	}
	if len(req.Picture) > board.MaxRows {
		writeErr(w, http.StatusBadRequest, errors.New("picture too tall"))
		return
	}
	for _, row := range req.Picture {
		if len(row) > board.MaxCols {
			writeErr(w, http.StatusBadRequest, errors.New("picture too wide"))
			return
		}
	}
	if req.Seconds <= 0 {
		req.Seconds = 30
	}
	if req.Seconds > 86400 {
		req.Seconds = 86400
	}
	hold := time.Duration(req.Seconds) * time.Second
	if len(req.Picture) > 0 {
		s.Engine.ShowPicture(board.NormalizePicture(req.Picture), hold)
	} else {
		s.Engine.ShowText(req.Text, req.Align, hold)
	}
	writeJSON(w, s.Engine.CurrentStatus())
}

func (s *Server) postControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !s.Engine.Command(req.Action) {
		writeErr(w, http.StatusBadRequest, errors.New("unknown action; use next, prev, pause, resume or toggle"))
		return
	}
	writeJSON(w, s.Engine.CurrentStatus())
}

func (s *Server) postPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text  string      `json:"text"`
		Align board.Align `json:"align"`
		Feed  string      `json:"feed"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	set := s.Store.Snapshot().Settings
	if req.Feed != "" {
		if s.Feeds == nil || (req.Feed != feeds.Weather && req.Feed != feeds.Stocks) {
			writeErr(w, http.StatusBadRequest, errors.New("unknown feed"))
			return
		}
		grid, colors := s.Feeds.Preview(req.Feed, set.Cols, set.Rows)
		writeJSON(w, map[string]any{"lines": grid, "colors": colors, "fits": true})
		return
	}
	writeJSON(w, board.Layout(board.ExpandTokens(req.Text, time.Now()), set.Cols, set.Rows, req.Align))
}

func (s *Server) postPicture(w http.ResponseWriter, r *http.Request) {
	if s.Artist == nil {
		writeErr(w, http.StatusNotFound, errors.New("picture drawing is not enabled"))
		return
	}
	var req struct {
		Description string `json:"description"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	req.Description = strings.TrimSpace(req.Description)
	if req.Description == "" || len(req.Description) > 500 {
		writeErr(w, http.StatusBadRequest, errors.New("describe the picture in 1-500 characters"))
		return
	}
	set := s.Store.Snapshot().Settings
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	pic, err := s.Artist.Draw(ctx, req.Description, set.Cols, set.Rows)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, pic)
}

func (s *Server) putAIKey(w http.ResponseWriter, r *http.Request) {
	if s.Artist == nil {
		writeErr(w, http.StatusNotFound, errors.New("picture drawing is not enabled"))
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Artist.SaveKey(req.Key); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, s.aiStatus())
}

func (s *Server) postFeed(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Feed    string `json:"feed"`
		Seconds int    `json:"seconds"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if s.Feeds == nil || (req.Feed != feeds.Weather && req.Feed != feeds.Stocks) {
		writeErr(w, http.StatusBadRequest, errors.New(`feed must be "weather" or "stocks"`))
		return
	}
	if req.Seconds <= 0 {
		req.Seconds = 20
	}
	if req.Seconds > 86400 {
		req.Seconds = 86400
	}
	s.Engine.ShowFeed(req.Feed, time.Duration(req.Seconds)*time.Second)
	writeJSON(w, s.Engine.CurrentStatus())
}

func (s *Server) putStocksKey(w http.ResponseWriter, r *http.Request) {
	if s.Feeds == nil {
		writeErr(w, http.StatusNotFound, errors.New("feeds are not enabled"))
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Feeds.SaveStocksKey(req.Key); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, s.Feeds.Status().Stocks)
}
