import SwiftUI

/// Shown when the Siri Remote is clicked: what's playing, which server,
/// the controls, and a way to switch servers.
struct InfoPanel: View {
    @Environment(AppModel.self) private var model
    @FocusState private var focus: Field?

    enum Field { case done, sound, server }

    var body: some View {
        ZStack {
            Color.black.opacity(0.55).ignoresSafeArea()
            VStack(alignment: .leading, spacing: 28) {
                HStack(alignment: .firstTextBaseline) {
                    Text("Clatterbox.").font(.system(size: 44, weight: .heavy))
                    Spacer()
                    Text(connectionText)
                        .font(.system(size: 24))
                        .foregroundStyle(model.isConnected ? .green : .orange)
                }
                Grid(alignment: .leading, horizontalSpacing: 30, verticalSpacing: 10) {
                    row("Server", model.serverName ?? "None")
                    row("Message", model.status.label.isEmpty ? "-" : model.status.label)
                    row("Rotation", model.status.paused ? "Paused" : "Playing")
                    if let rtt = model.rtt { row("Latency", String(format: "%.0f ms", rtt / 2)) }
                }
                .font(.system(size: 26))

                Divider()

                Grid(alignment: .leading, horizontalSpacing: 30, verticalSpacing: 8) {
                    help("◀︎  ▶︎", "Previous / next message (all TVs)")
                    help("Play/Pause", "Pause or resume the rotation (all TVs)")
                    help("▲  ▼", "Sound on / off (this TV)")
                    help("Back", "Close this panel")
                }
                .font(.system(size: 22))
                .foregroundStyle(.secondary)

                HStack(spacing: 24) {
                    Button("Done") { model.showInfo = false }
                        .focused($focus, equals: .done)
                    Button(model.muted ? "Turn Sound On" : "Turn Sound Off") { model.toggleMute() }
                        .focused($focus, equals: .sound)
                    Button("Change Server…") {
                        model.showInfo = false
                        model.showPicker = true
                    }
                    .focused($focus, equals: .server)
                }
            }
            .padding(50)
            .frame(width: 1100)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 36))
        }
        .onAppear { focus = .done }
        .onExitCommand { model.showInfo = false }
    }

    private var connectionText: String {
        if model.isConnected { return "Connected" }
        return model.hasTarget ? "Reconnecting…" : "Not connected"
    }

    private func row(_ k: String, _ v: String) -> some View {
        GridRow {
            Text(k).foregroundStyle(.secondary)
            Text(v)
        }
    }

    private func help(_ k: String, _ v: String) -> some View {
        GridRow {
            Text(k).fontWeight(.semibold)
            Text(v)
        }
    }
}
