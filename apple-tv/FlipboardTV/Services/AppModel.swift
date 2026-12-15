import Network
import Observation
import SwiftUI

/// App state: which server we follow, what the board shows, and the
/// Siri Remote actions. Every playlist command goes through the server so
/// all TVs stay on the same message.
@MainActor
@Observable
final class AppModel {
    private enum Target: Equatable {
        case discovered(id: String)
        case manual(String)
    }

    var show = PreparedShow(localBoard(["CLATTERBOX.", "", "LOOKING FOR", "A SERVER..."]))
    var status = PlaybackStatus.unknown
    var serverName: String?
    var isConnected = false
    var showPicker = false
    var showInfo = false
    var toast: String?
    var clockOffset: Double = 0
    var rtt: Double?
    private(set) var muted = false
    private(set) var displayName = "Apple TV"

    let browser = ServerBrowser()
    var hasTarget: Bool { target != nil }

    @ObservationIgnored private var target: Target?
    private let connection = BoardConnection()
    private let sound = SoundPlayer()
    private let defaults = UserDefaults.standard
    @ObservationIgnored private var lastSeq: Int64 = -1
    @ObservationIgnored private var toastTask: Task<Void, Never>?
    @ObservationIgnored private var started = false
    @ObservationIgnored private var autoPickerShown = false
    private let deviceID: String

    var savedServerID: String? {
        get { defaults.string(forKey: "serverId") }
        set { defaults.set(newValue, forKey: "serverId") }
    }

    var manualAddress: String? {
        get { defaults.string(forKey: "manualAddress") }
        set { defaults.set(newValue, forKey: "manualAddress") }
    }

    init() {
        let store = UserDefaults.standard
        if let id = store.string(forKey: "deviceId") {
            deviceID = id
        } else {
            let id = UUID().uuidString
            store.set(id, forKey: "deviceId")
            deviceID = id
        }
        muted = defaults.bool(forKey: "muted")
        displayName = defaults.string(forKey: "displayName") ?? "Apple TV"

        connection.hello = { [weak self] in self?.helloMessage() ?? .hello(id: "", name: "Apple TV") }
        connection.onMessage = { [weak self] in self?.handle($0) }
        connection.onConnectedChange = { [weak self] up in
            self?.isConnected = up
            if !up { self?.rtt = nil }
        }
        connection.onUnreachable = { [weak self] in self?.reResolve() }
        browser.onChange = { [weak self] in self?.serversChanged() }
    }

    private func helloMessage() -> ClientMessage { .hello(id: deviceID, name: displayName) }

    // MARK: Lifecycle

    func start() {
        guard !started else { return }
        started = true
        #if DEBUG
        // Used by scripts/screenshots.sh to open a screen without a remote.
        let args = ProcessInfo.processInfo.arguments
        if args.contains("-uiShowInfo") { showInfo = true }
        if args.contains("-uiShowPicker") { autoPickerShown = true; showPicker = true }
        #endif
        browser.start()
        if let address = manualAddress {
            connect(address: address)
        }
    }

    func scenePhaseChanged(_ phase: ScenePhase) {
        switch phase {
        case .active:
            if started, !isConnected, let url = connection.currentURL ?? manualAddress.flatMap(ServerBrowser.url(forAddress:)) {
                connection.connect(to: url)
            }
        case .background:
            sound.stop()
        default:
            break
        }
    }

    // MARK: Choosing a server

    private func serversChanged() {
        guard target == nil else { return }
        let servers = browser.servers
        if let saved = savedServerID, let s = servers.first(where: { $0.id == saved }) {
            choose(s)
        } else if servers.count == 1, savedServerID == nil {
            choose(servers[0])
        } else if !servers.isEmpty, !autoPickerShown {
            // Several servers, or the remembered one is gone: let the user pick.
            autoPickerShown = true
            showPicker = true
        }
    }

    func choose(_ server: ServerBrowser.Found) {
        target = .discovered(id: server.id)
        savedServerID = server.id
        manualAddress = nil
        serverName = server.name
        showPicker = false
        Task {
            do {
                let url = try await ServerBrowser.resolve(server.endpoint)
                if target == .discovered(id: server.id) { connection.connect(to: url) }
            } catch {
                flash("Couldn't reach \(server.name)")
                try? await Task.sleep(nanoseconds: 3_000_000_000)
                reResolve()
            }
        }
    }

    func connect(address: String) {
        guard let url = ServerBrowser.url(forAddress: address) else {
            flash("That address doesn't look right")
            return
        }
        target = .manual(address)
        manualAddress = address
        savedServerID = nil
        showPicker = false
        connection.connect(to: url)
    }

    /// The server may have a new IP address: look it up again by id.
    private func reResolve() {
        guard case let .discovered(id) = target else { return }
        if let s = browser.servers.first(where: { $0.id == id }) {
            choose(s)
        }
    }

    // MARK: Server messages

    private func handle(_ message: ServerMessage) {
        switch message {
        case let .welcome(info):
            serverName = info.name
            lastSeq = -1 // a restarted server counts from 1 again
            if case .discovered = target { savedServerID = info.id; target = .discovered(id: info.id) }
        case let .show(ev):
            guard ev.seq >= lastSeq else { return }
            lastSeq = ev.seq
            clockOffset = connection.offset
            show = PreparedShow(ev)
            updateStatus(ev.status)
            if !ev.tiles.isEmpty, !muted {
                let delay = Double(ev.showAt) - (ClockSync.localNow() + clockOffset)
                if delay > -300 { sound.play(inMs: delay) }
            }
        case let .status(s):
            updateStatus(s)
        case .pong:
            clockOffset = connection.offset
            rtt = connection.rtt
        case .unknown:
            break
        }
    }

    private func updateStatus(_ s: PlaybackStatus) {
        if status.label != "" && s.paused != status.paused {
            flash(s.paused ? "Paused" : "Playing")
        }
        status = s
    }

    // MARK: Remote actions

    func command(_ action: String) {
        guard isConnected else {
            flash(hasTarget ? "Reconnecting to server..." : "Not connected to a server")
            return
        }
        connection.send(.command(action))
    }

    func toggleMute() {
        muted.toggle()
        defaults.set(muted, forKey: "muted")
        if muted { sound.stop() }
        flash(muted ? "Sound off" : "Sound on")
    }

    func setDisplayName(_ name: String) {
        displayName = name
        defaults.set(name, forKey: "displayName")
        if isConnected { connection.send(helloMessage()) } // the server accepts a new hello any time
    }

    func flash(_ text: String) {
        toast = text
        toastTask?.cancel()
        toastTask = Task {
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            if !Task.isCancelled { toast = nil }
        }
    }
}
