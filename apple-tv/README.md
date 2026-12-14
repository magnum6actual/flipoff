# Flipboard for Apple TV

A SwiftUI tvOS app that turns an Apple TV into a split-flap board, driven by
the [`flipboardd`](../server) server on your Mac. Every TV in the house shows the
same message and flips the same tiles at the same moment.

## Build and install

1. Open `Flipboard.xcodeproj` in Xcode 16 or newer.
2. Select the **Flipboard** target › *Signing & Capabilities* and pick your team.
   A free Apple ID works for your own devices.
3. Pair your Apple TV (Xcode › Window › Devices and Simulators; on the TV:
   Settings › Remotes and Devices › Remote App and Devices), select it as the
   run destination, and press ⌘R.

Requires tvOS 17 or later. If you prefer [XcodeGen](https://github.com/yonaskolb/XcodeGen),
`project.yml` regenerates an equivalent project.

## Releasing to the App Store

Releases are uploaded to App Store Connect, where they appear in TestFlight.
From there you submit them for review. Everything uses Apple's own `xcodebuild`
with automatic signing, so there are no certificates or profiles to manage by hand.

**From GitHub Actions:** push a tag such as `tvos-v1.0.0`, or run *tvOS release*
from the Actions tab. The tag sets the version; the build number is a UTC timestamp.

**From a Mac:**

```bash
cd apple-tv
APPLE_TEAM_ID=ABCDE12345 VERSION=1.0.0 make testflight   # archive, sign, upload
APPLE_TEAM_ID=ABCDE12345 make ipa                         # signed .ipa, no upload
make archive-check                                        # unsigned release build
```

On a Mac where Xcode is signed in to your Apple ID, no API key is needed.

### What you need to set up once

1. **Apple Developer Program membership** (US$99/year) at developer.apple.com.
   Your **Team ID** is under *Membership details*.
2. **App ID.** In Certificates, Identifiers & Profiles, register the bundle ID
   `io.cardboardbox.flipboard`, or change `PRODUCT_BUNDLE_IDENTIFIER` in the project
   to one you own. No special capabilities are needed.
3. **App record.** In App Store Connect › Apps › **+** › New App: platform
   **tvOS**, the bundle ID above, the name **Clatterbox** (see [`store/`](store)),
   and an SKU. The API can't create this.
4. **App Store Connect API key** (for CI). In App Store Connect › Users and Access ›
   Integrations › App Store Connect API, create a key with the **Admin** role.
   Admin is required so automatic signing can create the cloud-managed
   distribution certificate. Note the **Key ID** and **Issuer ID**, and download the
   `.p8` file. It can only be downloaded once.
5. **GitHub secrets** (repository Settings › Secrets and variables › Actions):
   `APPLE_TEAM_ID`, `ASC_KEY_ID`, `ASC_ISSUER_ID`, and `ASC_PRIVATE_KEY` (the
   full text of the `.p8` file).
6. **Store listing**, filled in on App Store Connect before your first review:
   screenshots (1920×1080 or 3840×2160 Apple TV), description, privacy policy URL,
   age rating, and the App Privacy questionnaire (Flipboard collects no data;
   `PrivacyInfo.xcprivacy` declares the one API it uses).

Export compliance is pre-answered: `ITSAppUsesNonExemptEncryption = NO`, since the
app only talks to your server on your local network.

**App Review note:** the app does nothing useful without a Flipboard server, and
reviewers won't have one. In *App Review Information*, explain that it's a
companion to a self-hosted server. Expect pushback under guideline 2.1 unless
the reviewers can see it working: a demo video link in the notes helps, and a
built-in demo mode (local quotes when no server is found) would remove the
problem entirely.

## First launch

The app searches the network for Flipboard servers over Bonjour, the way the Plex
app finds Plex servers. Allow local network access when tvOS asks.

- One server found: it connects automatically.
- Several found: pick one. Your choice is remembered.
- Nothing found (for example on networks that block multicast): open the server
  list, choose *Or enter an address*, and type the Mac's IP address, e.g. `192.168.1.20:3547`.

You can also name the TV (e.g. "Kitchen") so you can tell your TVs apart in the
admin page.

## Siri Remote

| Button | Action |
|---|---|
| ◀︎ / ▶︎ (click or swipe) | Previous / next message, on **every** TV |
| Play/Pause | Pause or resume the rotation, on every TV |
| ▲ / ▼ | Sound on / off (this TV only) |
| Click (center) | Info panel: server, message *n / m*, controls, **Change Server…** |
| Back / Menu | Close the panel, or leave the app |

The screen saver is turned off while Flipboard is open. If the server goes away,
the board keeps its last message, shows a small *Reconnecting* badge, and
picks up again on its own. If the Mac gets a new IP address, the app finds it
again by its server ID.

## How it works

The app is deliberately thin. The Go server does layout, scheduling and all the
randomness, and the TV replays a scripted animation against a synchronized
clock (see [server/README.md](../server/README.md#how-sync-works)).

```
FlipboardTV/
  FlipboardApp.swift            app entry point
  Core/                       Foundation-only: wire protocol, clock sync, tile timeline
  Services/AppModel.swift     state, server choice, remote actions
  Services/ServerBrowser.swift Bonjour discovery (NWBrowser) and resolution
  Services/BoardConnection.swift WebSocket, reconnect, NTP-style clock sync
  Services/SoundPlayer.swift  the recorded flap sound, scheduled on the audio clock
  Views/                      board, tiles, info panel, server picker
  Resources/flap.mp3          recording of a real split-flap display
  Assets.xcassets             layered app icon + Top Shelf image
  PrivacyInfo.xcprivacy       privacy manifest (required for the App Store)
```

`TileView` draws each tile, and `TimelineView` only ticks while a transition is
running, so an idle board costs nothing.

The `Core` folder is also a Swift package, so the protocol and timing logic can
be tested on a Mac without a simulator:

```bash
cd apple-tv && swift test
```
