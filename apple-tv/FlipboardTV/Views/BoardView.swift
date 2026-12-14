import SwiftUI

/// Renders the board at the current server time. The TimelineView only ticks
/// while a transition is running; otherwise the board is static.
struct BoardView: View {
    let show: PreparedShow
    let clockOffset: Double
    @State private var animating = false

    var body: some View {
        GeometryReader { geo in
            let tile = Self.tileSize(for: geo.size, cols: show.cols, rows: show.rows)
            TimelineView(.animation(minimumInterval: nil, paused: !animating)) { context in
                let serverNow = context.date.timeIntervalSince1970 * 1000 + clockOffset
                BoardFrame(show: show, t: serverNow - Double(show.event.showAt), tile: tile)
            }
            .frame(width: geo.size.width, height: geo.size.height)
        }
        .task(id: "\(show.event.seq)-\(show.event.showAt)") {
            await runAnimationWindow()
        }
    }

    /// Ticks the timeline from now until the transition has settled.
    private func runAnimationWindow() async {
        let now = ClockSync.localNow() + clockOffset
        let end = Double(show.endTime) + 100
        guard end > now else {
            animating = false
            return
        }
        animating = true
        try? await Task.sleep(nanoseconds: UInt64((end - now) * 1_000_000))
        if !Task.isCancelled { animating = false }
    }

    /// Largest tile that fits, leaving room for gaps and the board's padding.
    static func tileSize(for size: CGSize, cols: Int, rows: Int) -> CGFloat {
        let w = size.width / (CGFloat(cols) * 1.07 + 1.9)
        let h = size.height / (CGFloat(rows) * 1.07 + 1.1)
        return max(4, floor(min(w, h)))
    }
}

/// One frame of the board.
struct BoardFrame: View {
    let show: PreparedShow
    let t: Double
    let tile: CGFloat

    var body: some View {
        let gap = max(2, tile * 0.07)
        VStack(spacing: gap) {
            ForEach(0..<show.rows, id: \.self) { r in
                HStack(spacing: gap) {
                    ForEach(0..<show.cols, id: \.self) { c in
                        TileView(visual: show.tile(r * show.cols + c, at: t), size: tile)
                            .equatable()
                    }
                }
            }
        }
        .padding(.vertical, tile * 0.55)
        .padding(.horizontal, tile * 0.95)
        .background(RoundedRectangle(cornerRadius: tile * 0.3).fill(Color(hex: "#1A1A1A")))
        .overlay(alignment: .topLeading) {
            AccentBar(color: show.event.accent, tile: tile)
                .padding(.leading, tile * 0.35)
                .padding(.top, tile * 0.55)
        }
        .overlay(alignment: .topTrailing) {
            AccentBar(color: show.event.accent, tile: tile)
                .padding(.trailing, tile * 0.35)
                .padding(.top, tile * 0.55)
        }
    }
}

/// The two small colored squares in each top corner.
struct AccentBar: View {
    let color: String
    let tile: CGFloat

    var body: some View {
        VStack(spacing: tile * 0.06) {
            ForEach(0..<2, id: \.self) { _ in
                RoundedRectangle(cornerRadius: 2)
                    .fill(Color(hex: color))
                    .frame(width: tile * 0.25, height: tile * 0.25)
            }
        }
        .animation(.easeInOut(duration: 0.5), value: color)
    }
}

extension Color {
    init(hex: String) {
        let c = parseHex(hex) ?? (0.13, 0.13, 0.13)
        self.init(red: c.r, green: c.g, blue: c.b)
    }
}
