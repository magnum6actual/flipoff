import Foundation

/// What one tile looks like at an instant.
struct TileVisual: Equatable, Sendable {
    var char: Character
    var color: String?  // flap background "#RRGGBB": a scramble color, or a picture tile's color
    var tilt: Double    // 0...1 settle wobble
}

/// A ShowEvent pre-processed for fast per-frame lookups.
/// Must stay in sync with tileState() in server/internal/web/static/board.js.
struct PreparedShow: Equatable, Sendable {
    struct Anim: Equatable, Sendable {
        let delay: Double
        let chars: [Character]
        let colors: [Int]
    }

    let event: ShowEvent
    let from: [Character]
    let to: [Character]
    let fromColors: [String?]
    let toColors: [String?]
    let anims: [Int: Anim]

    var cols: Int { event.cols }
    var rows: Int { event.rows }
    var tileCount: Int { event.cols * event.rows }
    var endTime: Int64 { event.showAt + Int64(event.duration) }

    init(_ ev: ShowEvent) {
        event = ev
        to = Self.flatten(ev.to, cols: ev.cols, rows: ev.rows)
        from = Self.flatten(ev.from, cols: ev.cols, rows: ev.rows)
        fromColors = Self.resolve(ev.fromColors, ev.colors, cols: ev.cols, rows: ev.rows)
        toColors = Self.resolve(ev.toColors, ev.colors, cols: ev.cols, rows: ev.rows)
        var a: [Int: Anim] = [:]
        for t in ev.tiles {
            let colors = t.k.map { c -> Int in Int(c.asciiValue ?? 48) - 48 }
            a[t.i] = Anim(delay: Double(t.d), chars: Array(t.s), colors: colors)
        }
        anims = a
    }

    private static func flatten(_ lines: [String], cols: Int, rows: Int) -> [Character] {
        var out = [Character](repeating: " ", count: cols * rows)
        for (r, line) in lines.prefix(rows).enumerated() {
            for (c, ch) in line.prefix(cols).enumerated() {
                out[r * cols + c] = ch
            }
        }
        return out
    }

    /// Turns a grid of palette codes into a flat array of hex colors.
    private static func resolve(_ grid: [String]?, _ table: [String: String]?, cols: Int, rows: Int) -> [String?] {
        var out = [String?](repeating: nil, count: cols * rows)
        guard let grid, let table else { return out }
        for (i, code) in flatten(grid, cols: cols, rows: rows).enumerated() where code != " " && code != "." {
            out[i] = table[String(code)]
        }
        return out
    }

    /// State of tile `i` at `t` ms after showAt.
    func tile(_ i: Int, at t: Double) -> TileVisual {
        guard let a = anims[i] else { return TileVisual(char: to[i], color: toColors[i], tilt: 0) }
        if t < a.delay { return TileVisual(char: from[i], color: fromColors[i], tilt: 0) }
        let tick = Double(max(event.tick, 1))
        let k = Int(((t - a.delay) / tick).rounded(.down))
        if k < a.chars.count {
            let p = a.colors[k]
            return TileVisual(char: a.chars[k], color: p >= 0 && p < event.palette.count ? event.palette[p] : nil, tilt: 0)
        }
        let st = t - a.delay - Double(a.chars.count) * tick
        return TileVisual(char: to[i], color: toColors[i], tilt: settleTilt(st, settle: Double(event.settle)))
    }
}

/// Settle wobble: eases 0 → 1 over the first third, then back to 0.
func settleTilt(_ st: Double, settle: Double) -> Double {
    guard st >= 0, st < settle, settle > 0 else { return 0 }
    let up = settle / 3
    let x = st < up ? st / up : 1 - (st - up) / (settle - up)
    return x * x * (3 - 2 * x)
}

/// Parses "#RRGGBB" into 0...1 components.
func parseHex(_ hex: String) -> (r: Double, g: Double, b: Double)? {
    var s = hex
    if s.hasPrefix("#") { s.removeFirst() }
    guard s.count == 6, let v = UInt32(s, radix: 16) else { return nil }
    return (Double((v >> 16) & 0xFF) / 255, Double((v >> 8) & 0xFF) / 255, Double(v & 0xFF) / 255)
}

/// True if dark text reads better on this background.
func isLight(_ hex: String) -> Bool {
    guard let c = parseHex(hex) else { return false }
    return 0.299 * c.r + 0.587 * c.g + 0.114 * c.b > 160.0 / 255.0
}

/// A static, centered board for local status screens ("SEARCHING…") shown
/// before any server is connected. Real messages are laid out by the server.
func localBoard(_ lines: [String], cols: Int = 22, rows: Int = 5, seq: Int64 = 0, at showAt: Int64 = 0) -> ShowEvent {
    let trimmed = Array(lines.prefix(rows))
    let top = (rows - trimmed.count) / 2
    var grid = [String](repeating: String(repeating: " ", count: cols), count: rows)
    for (n, raw) in trimmed.enumerated() {
        let line = String(raw.uppercased().prefix(cols))
        let left = (cols - line.count) / 2
        grid[top + n] = String(repeating: " ", count: left) + line + String(repeating: " ", count: cols - left - line.count)
    }
    return ShowEvent(seq: seq, showAt: showAt, cols: cols, rows: rows, from: grid, to: grid, tiles: [],
                     duration: 0, tick: 70, settle: 450, palette: [], accent: "#00FF7F", messageId: nil,
                     paused: false, index: -1, count: 0, override: false, label: "")
}
