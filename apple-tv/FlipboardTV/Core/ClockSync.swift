import Foundation

/// NTP-style estimate of the offset between this device's clock and the
/// server's: serverTime ≈ localTime + offset. The sample with the shortest
/// round trip has the least queueing error, so that one wins.
struct ClockSync: Sendable {
    private struct Sample { let rtt: Double; let offset: Double }
    private var samples: [Sample] = []
    private let capacity: Int

    init(capacity: Int = 8) { self.capacity = capacity }

    /// Offset in milliseconds (0 until the first pong).
    private(set) var offset: Double = 0
    /// Round trip of the best sample, in milliseconds.
    private(set) var bestRTT: Double?

    /// Record a pong: t0 = local send time, server = server time, t1 = local receive time.
    mutating func add(t0: Double, server: Double, t1: Double) {
        let rtt = t1 - t0
        guard rtt >= 0 else { return }
        samples.append(Sample(rtt: rtt, offset: server - (t0 + t1) / 2))
        if samples.count > capacity { samples.removeFirst(samples.count - capacity) }
        let best = samples.min { $0.rtt < $1.rtt }!
        offset = best.offset
        bestRTT = best.rtt
    }

    mutating func reset() {
        samples.removeAll()
        bestRTT = nil
    }

    static func localNow() -> Double { Date().timeIntervalSince1970 * 1000 }
}
