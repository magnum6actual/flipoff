import Foundation

/// The WebSocket link to a flipboardd server: reconnects with backoff, keeps
/// the clock in sync, and detects dead connections.
@MainActor
final class BoardConnection {
    var onMessage: ((ServerMessage) -> Void)?
    var onConnectedChange: ((Bool) -> Void)?
    /// Called after several failed attempts in a row (the server may have a new address).
    var onUnreachable: (() -> Void)?
    /// Supplies the hello message sent on every (re)connect.
    var hello: (() -> ClientMessage)?

    private(set) var clock = ClockSync()
    private var url: URL?
    private var socket: URLSessionWebSocketTask?
    private var runner: Task<Void, Never>?
    private var lastReceived = Date()

    var offset: Double { clock.offset }
    var rtt: Double? { clock.bestRTT }
    var currentURL: URL? { url }

    func connect(to url: URL) {
        disconnect()
        self.url = url
        runner = Task { [weak self] in
            var backoff: Double = 0.5
            var failures = 0
            while !Task.isCancelled {
                guard let self else { return }
                let connected = await self.runSession(url)
                if Task.isCancelled { return }
                self.onConnectedChange?(false)
                if connected {
                    backoff = 0.5
                    failures = 0
                } else {
                    failures += 1
                    if failures == 3 { self.onUnreachable?() }
                }
                try? await Task.sleep(nanoseconds: UInt64(backoff * 1_000_000_000))
                backoff = min(backoff * 2, 10)
            }
        }
    }

    func disconnect() {
        runner?.cancel()
        runner = nil
        socket?.cancel(with: .goingAway, reason: nil)
        socket = nil
        url = nil
    }

    func send(_ message: ClientMessage) {
        socket?.send(.string(message.encoded())) { _ in }
    }

    /// Runs one connection until it drops. Returns whether it ever connected.
    private func runSession(_ url: URL) async -> Bool {
        let ws = URLSession.shared.webSocketTask(with: url)
        socket = ws
        ws.resume()
        clock.reset()
        lastReceived = Date()
        if let hello { send(hello()) }

        let pinger = Task { [weak self] in
            for _ in 0..<5 {
                self?.send(.ping(t0: ClockSync.localNow()))
                try? await Task.sleep(nanoseconds: 150_000_000)
            }
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 15_000_000_000)
                guard let self, !Task.isCancelled else { return }
                if Date().timeIntervalSince(self.lastReceived) > 40 {
                    ws.cancel(with: .goingAway, reason: nil) // silent server: force a reconnect
                    return
                }
                self.send(.ping(t0: ClockSync.localNow()))
            }
        }
        defer {
            pinger.cancel()
            ws.cancel(with: .goingAway, reason: nil)
            if socket === ws { socket = nil }
        }

        var connected = false
        while !Task.isCancelled {
            let frame: URLSessionWebSocketTask.Message
            do { frame = try await ws.receive() } catch { break }
            lastReceived = Date()
            let data: Data
            switch frame {
            case let .string(s): data = Data(s.utf8)
            case let .data(d): data = d
            @unknown default: continue
            }
            guard let message = try? ServerMessage.decode(data) else { continue }
            if !connected {
                connected = true
                onConnectedChange?(true)
            }
            if case let .pong(t0, server) = message {
                clock.add(t0: t0, server: server, t1: ClockSync.localNow())
            }
            onMessage?(message)
        }
        return connected
    }
}
