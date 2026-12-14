import Foundation
import Network
import Observation

/// Finds Flipboard servers on the local network via Bonjour (`_flipboard._tcp`),
/// the way the Plex app finds Plex Media Servers.
@MainActor
@Observable
final class ServerBrowser {
    struct Found: Identifiable, Hashable {
        let id: String        // server id from the TXT record (stable across renames)
        let name: String
        let endpoint: NWEndpoint
    }

    static let serviceType = "_flipboard._tcp"

    private(set) var servers: [Found] = []
    @ObservationIgnored var onChange: (() -> Void)?
    @ObservationIgnored private var browser: NWBrowser?

    func start() {
        guard browser == nil else { return }
        let params = NWParameters()
        params.includePeerToPeer = false
        let b = NWBrowser(for: .bonjourWithTXTRecord(type: Self.serviceType, domain: nil), using: params)
        b.browseResultsChangedHandler = { [weak self] results, _ in
            let found: [Found] = results.compactMap { r in
                guard case let .service(name, _, _, _) = r.endpoint else { return nil }
                var id = name
                if case let .bonjour(txt) = r.metadata, let v = txt["id"], !v.isEmpty { id = v }
                return Found(id: id, name: name, endpoint: r.endpoint)
            }
            Task { @MainActor in
                guard let self else { return }
                self.servers = found.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
                self.onChange?()
            }
        }
        b.stateUpdateHandler = { [weak self] state in
            if case .failed = state {
                Task { @MainActor in
                    self?.browser?.cancel()
                    self?.browser = nil
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                    self?.start()
                }
            }
        }
        b.start(queue: .main)
        browser = b
    }

    func stop() {
        browser?.cancel()
        browser = nil
    }

    /// Resolves a Bonjour service to the server's WebSocket URL (IPv4).
    static func resolve(_ endpoint: NWEndpoint, timeout: TimeInterval = 6) async throws -> URL {
        let params = NWParameters.tcp
        if let ip = params.defaultProtocolStack.internetProtocol as? NWProtocolIP.Options {
            ip.version = .v4
        }
        let conn = NWConnection(to: endpoint, using: params)
        final class Once: @unchecked Sendable { var done = false }
        let once = Once()
        return try await withCheckedThrowingContinuation { (cont: CheckedContinuation<URL, Error>) in
            func finish(_ result: Result<URL, Error>) {
                guard !once.done else { return }
                once.done = true
                conn.cancel()
                cont.resume(with: result)
            }
            conn.stateUpdateHandler = { state in
                switch state {
                case .ready:
                    if case let .hostPort(host, port) = conn.currentPath?.remoteEndpoint,
                       let url = webSocketURL(host: host, port: port.rawValue) {
                        finish(.success(url))
                    } else {
                        finish(.failure(URLError(.cannotFindHost)))
                    }
                case let .failed(error):
                    finish(.failure(error))
                default:
                    break
                }
            }
            conn.start(queue: .main)
            DispatchQueue.main.asyncAfter(deadline: .now() + timeout) {
                finish(.failure(URLError(.timedOut)))
            }
        }
    }

    nonisolated private static func webSocketURL(host: NWEndpoint.Host, port: UInt16) -> URL? {
        switch host {
        case let .ipv4(addr):
            let b = [UInt8](addr.rawValue)
            guard b.count == 4 else { return nil }
            return URL(string: "ws://\(b[0]).\(b[1]).\(b[2]).\(b[3]):\(port)/ws")
        case let .name(name, _):
            return URL(string: "ws://\(name):\(port)/ws")
        default:
            return nil
        }
    }

    /// Builds the WebSocket URL for a typed address like "192.168.1.20" or "mac-mini.local:3547".
    nonisolated static func url(forAddress address: String) -> URL? {
        var a = address.trimmingCharacters(in: .whitespacesAndNewlines)
        for prefix in ["http://", "https://", "ws://", "wss://"] where a.lowercased().hasPrefix(prefix) {
            a.removeFirst(prefix.count)
        }
        if let slash = a.firstIndex(of: "/") { a = String(a[..<slash]) }
        guard !a.isEmpty else { return nil }
        if !a.contains(":") { a += ":3547" }
        return URL(string: "ws://\(a)/ws")
    }
}
