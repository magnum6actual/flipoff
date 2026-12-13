import Foundation

// Wire format shared with the flipboardd server (see server/internal/hub).
// The server does all layout and randomness; the TV only replays events.

/// The scripted animation of one tile. Frame `k` of `s`/`k` is shown from
/// `d + k * tick` ms after `showAt`; the target character lands after the
/// last frame and settles for `settle` ms.
struct TileAnim: Decodable, Equatable, Sendable {
    let i: Int       // tile index, row-major
    let d: Int       // delay in ms
    let s: String    // scramble characters, one per frame
    let k: String    // palette index per frame, as digits
}

/// Playback state for overlays.
struct PlaybackStatus: Decodable, Equatable, Sendable {
    var paused: Bool
    var index: Int
    var count: Int
    var `override`: Bool
    var label: String

    static let unknown = PlaybackStatus(paused: false, index: -1, count: 0, override: false, label: "")
}

/// A complete transition. With the server clock, it fully determines every
/// frame, so all TVs render identically.
struct ShowEvent: Decodable, Equatable, Sendable {
    let seq: Int64
    let showAt: Int64        // unix ms, server clock
    let cols: Int
    let rows: Int
    let from: [String]
    let to: [String]
    let tiles: [TileAnim]
    let duration: Int        // ms
    let tick: Int            // ms per scramble frame
    let settle: Int          // ms
    let palette: [String]    // "#RRGGBB"
    let accent: String
    let messageId: String?
    let paused: Bool
    let index: Int
    let count: Int
    let `override`: Bool
    let label: String
    // Pictures: per-tile palette codes for the resting state before and
    // after the transition (' ' or '.' = no color), and the code → "#RRGGBB"
    // table. Absent for plain text messages.
    var fromColors: [String]? = nil
    var toColors: [String]? = nil
    var colors: [String: String]? = nil

    var status: PlaybackStatus {
        PlaybackStatus(paused: paused, index: index, count: count, override: `override`, label: label)
    }
}

struct ServerInfo: Decodable, Equatable, Sendable {
    let id: String
    let name: String
    let version: String
    let `protocol`: Int
}

/// A message received from the server.
enum ServerMessage: Equatable, Sendable {
    case welcome(ServerInfo)
    case show(ShowEvent)
    case status(PlaybackStatus)
    case pong(t0: Double, server: Double)
    case unknown(String)

    private struct Envelope: Decodable { let type: String }
    private struct Welcome: Decodable { let server: ServerInfo }
    private struct Pong: Decodable { let t0: Double; let server: Double }

    static func decode(_ data: Data) throws -> ServerMessage {
        let dec = JSONDecoder()
        let type = try dec.decode(Envelope.self, from: data).type
        switch type {
        case "welcome": return .welcome(try dec.decode(Welcome.self, from: data).server)
        case "show": return .show(try dec.decode(ShowEvent.self, from: data))
        case "status": return .status(try dec.decode(PlaybackStatus.self, from: data))
        case "pong":
            let p = try dec.decode(Pong.self, from: data)
            return .pong(t0: p.t0, server: p.server)
        default: return .unknown(type)
        }
    }
}

/// Messages the TV sends.
enum ClientMessage: Sendable {
    case hello(id: String, name: String)
    case ping(t0: Double)
    case command(String)

    func encoded() -> String {
        let obj: [String: Any]
        switch self {
        case let .hello(id, name):
            obj = ["type": "hello", "id": id, "name": name, "platform": "tvOS", "role": "display"]
        case let .ping(t0):
            obj = ["type": "ping", "t0": t0]
        case let .command(action):
            obj = ["type": "command", "action": action]
        }
        let data = (try? JSONSerialization.data(withJSONObject: obj)) ?? Data("{}".utf8)
        return String(decoding: data, as: UTF8.self)
    }
}
