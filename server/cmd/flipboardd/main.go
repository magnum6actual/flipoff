// Command flipboardd is the Flipboard server: it keeps the message playlist,
// drives every Flipboard display on the network in sync, announces itself over
// Bonjour, and serves a web admin page.
//
//	flipboardd serve [--port 3547] [--data DIR] [--password PW]
//	sudo flipboardd install [--user] [serve flags]   start automatically at boot
//	sudo flipboardd uninstall [--user]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cardboardbox-io/clatterbox/server/internal/artist"
	"github.com/cardboardbox-io/clatterbox/server/internal/board"
	"github.com/cardboardbox-io/clatterbox/server/internal/engine"
	"github.com/cardboardbox-io/clatterbox/server/internal/feeds"
	"github.com/cardboardbox-io/clatterbox/server/internal/hub"
	"github.com/cardboardbox-io/clatterbox/server/internal/imessage"
	"github.com/cardboardbox-io/clatterbox/server/internal/mdns"
	"github.com/cardboardbox-io/clatterbox/server/internal/service"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
	"github.com/cardboardbox-io/clatterbox/server/internal/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// DefaultPort spells FLIP on a phone keypad.
const DefaultPort = 3547

func main() {
	log.SetFlags(log.LstdFlags)
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "install":
		err = install(args)
	case "uninstall":
		err = uninstall(args)
	case "version":
		fmt.Println(version)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "flipboardd:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `Flipboard server

Usage:
  flipboardd serve [flags]              run the server (default command)
  sudo flipboardd install [flags]       start automatically at boot (launchd / systemd)
  flipboardd install --user [flags]     macOS: start at login instead, no sudo needed
  sudo flipboardd uninstall [--user]    remove the boot service
  flipboardd version

Serve flags (also accepted by install):
  --port N          HTTP port (default 3547)
  --data DIR        data directory (default: ~/Library/Application Support/Flipboard on macOS)
  --password PW     protect the admin page and API (or set FLIPBOARD_PASSWORD)
  --no-bonjour      don't announce the server on the local network
  --imessage-db F   Messages database to watch (default ~/Library/Messages/chat.db)
`)
}

type serveFlags struct {
	port      int
	data      string
	password  string
	noBonjour bool
	chatDB    string
}

func parseServe(fs *flag.FlagSet, args []string) (*serveFlags, error) {
	f := &serveFlags{}
	fs.IntVar(&f.port, "port", DefaultPort, "HTTP port")
	fs.StringVar(&f.data, "data", "", "data directory")
	fs.StringVar(&f.password, "password", os.Getenv("FLIPBOARD_PASSWORD"), "admin password")
	fs.BoolVar(&f.noBonjour, "no-bonjour", false, "disable Bonjour")
	fs.StringVar(&f.chatDB, "imessage-db", "", "Messages database (default ~/Library/Messages/chat.db)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if f.data == "" {
		f.data = defaultDataDir()
	}
	return f, nil
}

func defaultDataDir() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Flipboard")
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "flipboard")
	}
	return filepath.Join(home, ".config", "flipboard")
}

func serve(args []string) error {
	f, err := parseServe(flag.NewFlagSet("serve", flag.ExitOnError), args)
	if err != nil {
		return err
	}
	st, err := store.Open(f.data)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(f.port))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	info := func() hub.ServerInfo {
		d := st.Snapshot()
		return hub.ServerInfo{ID: d.ServerID, Name: d.Settings.Name, Version: version, Protocol: hub.ProtocolVersion}
	}
	h := hub.New(info)
	adminURL := fmt.Sprintf("%s:%d", primaryIP(), f.port)
	eng := engine.New(st, h.Broadcast, "CLATTERBOX\n\nADD MESSAGES AT\n"+adminURL)
	h.Engine = eng

	// Bonjour: restart the advertisement whenever the server is renamed.
	var adMu sync.Mutex
	var adCancel context.CancelFunc
	advertise := func(name string) {
		if f.noBonjour {
			return
		}
		adMu.Lock()
		defer adMu.Unlock()
		if adCancel != nil {
			adCancel()
		}
		actx, cancel := context.WithCancel(ctx)
		adCancel = cancel
		id := st.Snapshot().ServerID
		err := mdns.Advertise(actx, mdns.Service{
			Instance: name,
			Port:     f.port,
			HostID:   id,
			TXT:      []string{"id=" + id, "proto=" + strconv.Itoa(hub.ProtocolVersion), "version=" + version, "path=/ws"},
		})
		if err != nil {
			log.Printf("bonjour: %v (displays can still connect by address)", err)
		}
	}
	advertise(st.Snapshot().Settings.Name)

	// Weather and stock prices, as playlist items and/or every N minutes.
	fd := &feeds.Service{
		Settings:      func() store.Settings { return st.Snapshot().Settings },
		StocksKeyFile: filepath.Join(f.data, "finnhub-key"),
		OnInterval: func(feed string) {
			if eng.CurrentStatus().Override {
				return // don't cover a "show now" message or a text
			}
			set := st.Snapshot().Settings
			secs := set.Weather.Seconds
			if feed == feeds.Stocks {
				secs = set.Stocks.Seconds
			}
			eng.ShowFeed(feed, time.Duration(secs)*time.Second)
		},
	}
	eng.Feeds = fd
	go fd.Run(ctx)

	// Pictures drawn by Claude from a description.
	art := &artist.Artist{KeyFile: filepath.Join(f.data, "anthropic-key")}

	// iMessage: texts from allowed senders go on every board.
	im := &imessage.Watcher{
		DBPath:   f.chatDB,
		Settings: func() store.IMessageSettings { return st.Snapshot().Settings.IMessage },
		OnMessage: func(m imessage.Message) {
			log.Printf("imessage from %s: %q", m.Sender, m.Text)
			secs := time.Duration(st.Snapshot().Settings.IMessage.Seconds) * time.Second
			text := strings.TrimSpace(m.Text)
			if desc, ok := drawRequest(text); ok {
				go func() { // drawing takes a while; don't hold up the next text
					set := st.Snapshot().Settings
					dctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
					defer cancel()
					pic, err := art.Draw(dctx, desc, set.Cols, set.Rows)
					if err != nil {
						log.Printf("imessage draw %q: %v", desc, err)
						return
					}
					eng.ShowPicture(pic.Rows, secs)
				}()
				return
			}
			switch cmd := strings.ToLower(text); cmd {
			case "next", "prev", "previous", "pause", "resume", "play":
				eng.Command(cmd)
			case "weather", "stocks":
				eng.ShowFeed(cmd, secs)
			default:
				eng.ShowText(m.Text, board.AlignCenter, secs)
			}
		},
	}
	go im.Run(ctx)

	srv := &web.Server{
		Store: st, Engine: eng, Hub: h, Info: info, Password: f.password,
		OnSettings: func(s store.Settings) { advertise(s.Name) },
		IMessage:   func() any { return im.Status() },
		Artist:     art,
		Feeds:      fd,
	}
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}

	eng.Start()
	defer eng.Stop()

	log.Printf("Flipboard server %s: admin page at http://%s/ (data in %s)", version, adminURL, f.data)
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(sctx)
	time.Sleep(100 * time.Millisecond) // let the Bonjour goodbye go out
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// primaryIP guesses the LAN address people should type into a browser.
func primaryIP() string {
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil { // no packets are sent
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).IP.String()
	}
	if h, err := os.Hostname(); err == nil {
		return h
	}
	return "localhost"
}

func serviceOptions(args []string, name string) (service.Options, error) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	perUser := fs.Bool("user", false, "macOS: start at login (LaunchAgent) instead of at boot")
	f, err := parseServe(fs, args)
	if err != nil {
		return service.Options{}, err
	}
	o, err := service.Defaults()
	if err != nil {
		return o, err
	}
	o.PerUser = *perUser
	dataSet := false
	fs.Visit(func(fl *flag.Flag) { dataSet = dataSet || fl.Name == "data" })
	if !dataSet {
		// under sudo the default data dir must be the target user's, not root's
		if runtime.GOOS == "darwin" {
			f.data = filepath.Join(o.Home, "Library", "Application Support", "Flipboard")
		} else {
			f.data = filepath.Join(o.Home, ".config", "flipboard")
		}
	}
	o.Args = []string{"--data", f.data}
	if f.port != DefaultPort {
		o.Args = append(o.Args, "--port", strconv.Itoa(f.port))
	}
	if f.password != "" {
		o.Args = append(o.Args, "--password", f.password)
	}
	if f.noBonjour {
		o.Args = append(o.Args, "--no-bonjour")
	}
	if f.chatDB != "" {
		o.Args = append(o.Args, "--imessage-db", f.chatDB)
	}
	return o, nil
}

func install(args []string) error {
	o, err := serviceOptions(args, "install")
	if err != nil {
		return err
	}
	if err := service.Install(o); err != nil {
		return err
	}
	fmt.Printf("Installed %s\nFlipboard will now start automatically (running as %s).\nAdmin page: http://%s:%d/\n", service.Path(o), o.User, primaryIP(), portOf(o.Args))
	return nil
}

func uninstall(args []string) error {
	o, err := serviceOptions(args, "uninstall")
	if err != nil {
		return err
	}
	if err := service.Uninstall(o); err != nil {
		return err
	}
	fmt.Println("Flipboard will no longer start automatically.")
	return nil
}

func portOf(args []string) int {
	for i, a := range args {
		if a == "--port" && i+1 < len(args) {
			if p, err := strconv.Atoi(args[i+1]); err == nil {
				return p
			}
		}
	}
	return DefaultPort
}

// drawRequest recognizes "draw <description>" texts.
func drawRequest(text string) (string, bool) {
	if len(text) < 6 || !strings.EqualFold(text[:5], "draw ") {
		return "", false
	}
	desc := strings.TrimSpace(text[5:])
	return desc, desc != ""
}
