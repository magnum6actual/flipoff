# flipboardd: the Flipboard server

`flipboardd` runs on an always-on Mac (a Mac mini is ideal), much like Plex Media
Server. It:

- keeps the **message playlist** and board settings (`flipboard.json` in the data directory),
- drives **every Flipboard display in sync**: Apple TVs and browser displays all flip the same tiles at the same moment,
- **announces itself on the local network** over Bonjour (`_flipboard._tcp`), so Apple TVs find it with no setup,
- **starts at boot** through launchd,
- serves a **web admin page** for editing what the board shows.

It's a single Go binary with no runtime dependencies. The admin page and the
browser display are embedded in it.

## Install on the Mac mini

You need Go 1.24+ (`brew install go`).

```bash
cd server
make install          # builds, copies to /usr/local/bin, installs the boot service (asks for your password)
```

That's it. Open the admin page at **http://<mac-mini>.local:3547/**. Port 3547
spells FLIP on a phone keypad.

`make install` runs `sudo flipboardd install`, which writes
`/Library/LaunchDaemons/io.cardboardbox.flipboardd.plist`. That's a LaunchDaemon,
so the server starts at boot before anyone logs in, runs as your user, and is
restarted if it ever exits. Data lives in
`~/Library/Application Support/Flipboard`, logs in `~/Library/Logs/Flipboard/flipboardd.log`.

Other options:

```bash
flipboardd install --user        # LaunchAgent: start when you log in instead (no sudo)
sudo flipboardd install --port 8080 --password hunter2
sudo flipboardd uninstall        # stop it starting automatically
flipboardd serve --data ./data   # just run it in the foreground
```

On Linux, `sudo flipboardd install` writes a systemd unit instead.

**Mac mini tips (same as for Plex):**
- System Settings › Energy: turn on *Prevent automatic sleeping when the display is off*.
  If the Mac sleeps, the TVs keep showing the last message and reconnect when it wakes.
- If macOS asks whether `flipboardd` may accept incoming network connections, click *Allow*.

## Text the board (iMessage)

Send an iMessage to the Mac mini and every board shows it, e.g. *"board: Dinner's ready!"*.

flipboardd reads new messages from the Mac's Messages database
(`~/Library/Messages/chat.db`) read-only, every 2 seconds. It never sends
anything and never touches the database.

**One-time macOS setup on the Mac mini:**

1. **Sign in to iMessage.** Open Messages, sign in with an Apple ID, and turn on
   iMessage. A dedicated Apple ID just for the board works best. It gets its
   own address that the family can text, and your personal texts never pass
   through the board's filter. If you use your own Apple ID, set a prefix (below).
2. **Stay logged in.** Messages only receives texts while a user is logged in.
   Under System Settings › Users & Groups, turn on *Automatically log in as* for
   that user, so it keeps working after a power cut. That user must also be the one
   flipboardd runs as (`make install` uses the user who ran it).
3. **Grant Full Disk Access.** macOS protects `chat.db`. Open System Settings ›
   Privacy & Security › Full Disk Access, click **+**, press ⌘⇧G, enter
   `/usr/local/bin/flipboardd`, add it, and make sure the switch is on. Then restart
   the server with `sudo launchctl kickstart -k system/io.cardboardbox.flipboardd`.
   **After every `make install` (a rebuilt binary), turn the switch off and on again**:
   macOS ties the permission to that exact build.
4. **Turn it on in the admin page** (iMessage section):
   - **Allowed senders**: phone numbers and/or Apple ID emails, one per line. Only these
     people can put text on the board. Any formatting works: `(555) 123-4567` matches `+15551234567`.
     With an empty list, everything is ignored.
   - **Only texts starting with** (optional), e.g. `board:`. Other texts are
     ignored, and the prefix is removed before the text is shown.
   - **Keep on board for**: seconds before the playlist resumes (0 = until someone presses Next).

The status pill says *Watching Messages* when it's working. If it says *Needs
setup*, the message underneath explains why; usually Full Disk Access is missing.

A text that is exactly `next`, `prev`, `pause` or `resume` (after the prefix)
controls the playlist instead of being shown, and `weather` or `stocks` shows
those feeds. A text starting with `draw `
(e.g. `draw a jack-o'-lantern`) paints a picture (see below) once Claude has
drawn it, usually within a minute. Photos, tapbacks and your own replies are ignored.

## Weather and stock prices

The **Weather & stocks** card on the admin page sets up two live feeds:

```
      OAKLAND                  AAPL      227.48 +1.2%    (change in green
 62F PARTLY CLOUDY             MSFT      415.10 -0.4%     or red tiles)
 HIGH 66F LOW 52F              NVDA      138.25 +3.0%
WIND 9 MPH HUM 68%
```

There are two ways to show them, and you can use both:

- **In the playlist**: *+ Add weather to playlist* / *+ Add stocks to playlist*
  adds a live item that shows the latest data whenever its turn comes up.
- **Every N minutes**: *Also show every (min)* interrupts the playlist on that
  schedule for *For (s)* seconds, then carries on. It never covers a "show
  now" message or an iMessage that is still up.

**Show … now** buttons, the `POST /api/feed` endpoint and the iMessage texts
`weather` and `stocks` show them on demand.

**Weather** comes from [Open-Meteo](https://open-meteo.com): no account or key.
Enter a location as `City, State`, `City, Country` or `latitude, longitude`, and
pick °F/mph or °C/km/h. It's refreshed every 10 minutes. Open-Meteo's free API is
for non-commercial use, which a home board is.

**Stock prices** come from [Finnhub](https://finnhub.io), which needs a free API
key: sign up at finnhub.io, copy the key from the dashboard, and paste it into
*Finnhub API key* (or set `FINNHUB_API_KEY` for the service). The key is saved to
`finnhub-key` in the data folder (mode 600), sent only in a request header, and
never shown again. Enter tickers like `AAPL MSFT NVDA` (up to 20). Prices are
refreshed every 5 minutes, which is one request per ticker, well inside the free
tier's 60 a minute. The change is against the previous close. If there are more
tickers than board rows, each showing pages to the next few. The free tier
covers US stocks; indexes such as `^GSPC` aren't included, so use an ETF like
`SPY` instead.

Data is fetched in the background, so the board never waits on the network.
If a fetch fails, the last good data stays up and the admin page shows the error.

## Draw pictures

Every flap can show a solid color, so the board doubles as a low-resolution
pixel display. Type a description in **Draw a picture** on the admin page
(or text `draw …`), and flipboardd asks Claude (`claude-opus-5-5`) to paint it on a
grid the size of your board, using the board's 12 colors. Preview it, then
**Show now** or **Add to playlist**. A picture in the playlist flips in like any
other message, and every TV stays in sync.

This needs Anthropic API access for the user flipboardd runs as. Pick one:

1. **Sign in with the `ant` CLI** (no key to copy): run `ant auth login` *as the
   user flipboardd runs as* (for the default LaunchDaemon install, that's the user
   who ran `make install`), then restart flipboardd.
2. **Paste an API key** from console.anthropic.com into *Anthropic API key* on the
   admin page. It's saved to `anthropic-key` in the data folder (mode 600) and
   is never sent back to the browser. It takes priority over the other two.
3. Set `ANTHROPIC_API_KEY` in the service's environment.

Each drawing is one API request of a few thousand tokens, which costs a few
cents at most. Nothing is sent to Anthropic unless someone asks for a drawing.
If Claude's safety filters decline a description, the request is retried on a
fallback model automatically (the API's server-side fallbacks); if that also
declines, the admin page says so.

## Command line

```
flipboardd serve [--port 3547] [--data DIR] [--password PW] [--no-bonjour] [--imessage-db FILE]
flipboardd install [--user] [same flags]
flipboardd uninstall [--user]
flipboardd version
```

`--password` (or `FLIPBOARD_PASSWORD`) protects the admin page and API with HTTP
basic auth (any username). Displays never need it.

## Admin page

- **Live preview** of the board, plus Prev / Pause / Next for every TV.
- **Show now**: interrupt the playlist with a one-off message for N seconds.
- **Playlist**: free text per message. Line breaks are kept, long lines word-wrap,
  and there's a live tile preview with a warning if the text doesn't fit. Each
  message has its own hold time, alignment and enabled toggle, and can be reordered.
  Live tokens: `{TIME}`, `{TIME24}`, `{DATE}`, `{DAY}`, `{YEAR}`.
- **Settings**: server name (what the TVs show), board size (default 22×5), default hold
  time, shuffle, and the scramble and accent color palettes.
- **Weather & stocks**: live feeds in the playlist and/or every N minutes (see above).
- **Draw a picture**: describe it, and Claude paints it in colored flaps (see above).
- **iMessage**: let chosen people text the board (see below).
- **Connected displays**, with network latency.

There's also a full-screen browser display at **/display**, which works on any
smart TV browser or old laptop and stays in sync with the Apple TVs.

## HTTP API

Handy for Shortcuts, Home Assistant and cron. Mutating requests must send
`Content-Type: application/json`.

```bash
# Put something on every board for 60 seconds, then go back to the playlist
curl -X POST http://mac-mini.local:3547/api/show \
     -H 'Content-Type: application/json' \
     -d '{"text":"DINNER IS READY","seconds":60}'

curl -X POST http://mac-mini.local:3547/api/control -H 'Content-Type: application/json' -d '{"action":"next"}'
# actions: next, prev, pause, resume, toggle

curl http://mac-mini.local:3547/api/state           # settings, playlist, status, displays
curl -X PUT  .../api/messages  -d '[{"text":"HELLO","enabled":true,"hold":10}]'   # replace the playlist
curl -X PUT  .../api/settings  -d '{"cols":22,"rows":5}'                          # change any settings
curl -X POST .../api/preview   -d '{"text":"HELLO WORLD"}'                         # lay out without showing
curl -X POST .../api/picture   -d '{"description":"a red heart"}'                  # draw (returns {"title","rows"}; not shown)
curl -X POST .../api/show      -d '{"picture":["..RR..",".RRRR."],"seconds":60}'  # show a picture
curl -X PUT  .../api/ai-key    -d '{"key":"sk-ant-..."}'                           # save the API key ("" removes it)
curl -X POST .../api/feed      -d '{"feed":"weather","seconds":30}'                # show weather (or "stocks") now
curl -X PUT  .../api/stocks-key -d '{"key":"..."}'                                 # save the Finnhub key ("" removes it)
curl -X PUT  .../api/settings  -d '{"weather":{"location":"Oakland, CA","everyMinutes":30},"stocks":{"symbols":["AAPL","MSFT"]}}'
```

Picture rows use one character per tile: `R` red, `O` orange, `Y` yellow,
`G` green, `T` teal, `B` blue, `N` navy, `V` violet, `P` pink, `W` white,
`K` brown, `A` gray, `.` empty. Playlist messages accept the same
`"picture"` field. Smaller pictures are centered on the board. A playlist message
with `"feed":"weather"` or `"feed":"stocks"` shows that live feed.

## How sync works

The server does all the thinking and the displays only play it back.

1. When the board should change, the server lays out the text (word wrap,
   centering) and **scripts the whole animation**: which tiles change, each
   tile's start delay, and the exact random characters and colors it flips
   through. The script goes into one `show` event that also carries
   `showAt`, a moment about 300 ms in the future on the server's clock.
2. Each display keeps an NTP-style estimate of the server clock (ping/pong over
   the WebSocket, keeping the fastest round trip), so a TV with a wrong clock
   still starts on time.
3. A display draws every frame as a pure function of `(event, server time)`.
   Two TVs can't drift apart, and a TV that joins mid-transition picks up at
   the same frame as the others.

Remote-control presses on any TV go to the server, which applies them and
broadcasts the result, so every TV follows. As on a real board, Next/Prev
pressed mid-flip is queued until the current flip settles.

WebSocket protocol (`/ws`, JSON text frames):

| Direction | Message |
|---|---|
| server → display | `welcome` `{server:{id,name,version,protocol}}` |
| server → display | `show` `{seq, showAt, cols, rows, from[], to[], tiles[{i,d,s,k}], duration, tick, settle, palette[], accent, paused, label, …}` |
| server → display | `status` `{paused, index, count, override, label}` |
| server → display | `pong` `{t0, server}` |
| display → server | `hello` `{id, name, platform, role}` · `ping` `{t0}` · `command` `{action}` |

Tile `i` shows `from` until `showAt + d`, then frame *k* of `s` on palette
color `k[k]` from `showAt + d + k·tick`, then its `to` character with a
`settle` ms wobble.

## Development

```bash
make test     # go vet + race-enabled tests
make run      # foreground server with ./data
make mac      # darwin arm64/amd64 binaries (universal with lipo on a Mac)
```

Layout: `cmd/flipboardd` (CLI), `internal/board` (layout + animation scripts),
`internal/engine` (playlist and scheduling), `internal/hub` (WebSockets),
`internal/mdns` (Bonjour), `internal/imessage` (Messages watcher), `internal/service` (launchd/systemd),
`internal/store` (persistence), `internal/web` (HTTP API + embedded pages).
