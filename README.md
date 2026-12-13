# Flipboard.

**Turn any TV into a retro split-flap display.** The classic flip-board look, without the $3,500 hardware. And it's free.

![Flipboard Screenshot](screenshot.png)

## New: Apple TV app + home server

Run Flipboard on every TV in the house, all in sync, managed from one web page:

- **[`server/`](server)**: `flipboardd`, a small Go server for your Mac mini, in
  the spirit of Plex Media Server. It holds the message playlist, keeps every
  board flipping in lockstep, announces itself on your network over Bonjour,
  starts at boot, and has a web admin page (`http://<mac>.local:3547/`).
  Family members can text the board over iMessage, and Claude can paint a
  picture from a description using the colored flaps. It can also show the
  weather and stock prices.
- **[`apple-tv/`](apple-tv)**: a SwiftUI tvOS app with the split-flap
  animation and Siri Remote controls. It finds the server automatically.

```bash
cd server && make install      # on the Mac mini: build, install, start at boot
open apple-tv/Flipboard.xcodeproj # build and run on your Apple TV
```

Any browser can join as a synced display at `http://<mac>.local:3547/display`.
See [server/README.md](server/README.md) and [apple-tv/README.md](apple-tv/README.md).

## What is this?

Flipboard is a free, open-source web app that emulates a classic mechanical split-flap (flip-board) airport terminal display — the kind you'd see at train stations and airports. It runs full-screen in any browser, turning a TV or large monitor into a beautiful retro display.

No accounts. No subscriptions. No $199 fee. Just open `index.html` and go.

## Features

- Realistic split-flap animation with colorful scramble transitions
- Authentic mechanical clacking sound (recorded from a real split-flap display)
- Auto-rotating inspirational quotes
- Fullscreen TV mode (press `F`)
- Keyboard controls for manual navigation
- Works offline — zero external dependencies
- Responsive from mobile to 4K displays
- Pure vanilla HTML/CSS/JS — no frameworks, no build tools, no npm

## Quick Start

1. Clone the repo
2. Open `index.html` in a browser (or serve with any static file server)
3. Click anywhere to enable audio
4. Press `F` for fullscreen TV mode

```bash
# Or serve locally:
python3 -m http.server 8080
# Then open http://localhost:8080
```

## Keyboard Shortcuts

| Key | Action |
|-----|--------|
| `Enter` / `Space` | Next message |
| `Arrow Left` | Previous message |
| `Arrow Right` | Next message |
| `F` | Toggle fullscreen |
| `M` | Toggle mute |
| `Escape` | Exit fullscreen |

## How It Works

Each tile on the board is an independent element that can animate through a scramble sequence (rapid random characters with colored backgrounds) before settling on the final character. Only tiles whose content changes between messages animate — just like a real mechanical board.

The sound is a single recorded audio clip of a real split-flap transition, played once per message change to perfectly sync with the visual animation.

## File Structure

```
flipboard/
  index.html           — Single-page app
  css/
    reset.css          — CSS reset
    layout.css         — Page layout (header, hero, board)
    board.css          — Board container and accent bars
    tile.css           — Tile styling and 3D flip animation
    responsive.css     — Media queries for all screen sizes
  js/
    main.js            — Entry point and UI wiring
    Board.js           — Grid manager and transition orchestration
    Tile.js            — Individual tile animation logic
    SoundEngine.js     — Audio playback with Web Audio API
    MessageRotator.js  — Quote rotation timer
    KeyboardController.js — Keyboard shortcut handling
    constants.js       — Configuration (grid size, colors, quotes)
    flapAudio.js       — Embedded audio data (base64)
```

## Customization

Edit `js/constants.js` to change:
- **Messages**: Add your own quotes or text
- **Grid size**: Adjust `GRID_COLS` and `GRID_ROWS`
- **Timing**: Tweak `SCRAMBLE_DURATION`, `STAGGER_DELAY`, etc.
- **Colors**: Modify `SCRAMBLE_COLORS` and `ACCENT_COLORS`

## License

MIT — do whatever you want with it.

Flipboard started as a fork of [FlipOff](https://github.com/magnum6actual/flipoff), the open-source split-flap web app (MIT).
