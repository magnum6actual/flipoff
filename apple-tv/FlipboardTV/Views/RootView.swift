import SwiftUI
import UIKit

/// The full-screen board plus Siri Remote handling.
///
/// Siri Remote:
///   ◀︎ / ▶︎ (swipe or click)   previous / next message, on every TV
///   Play/Pause              pause or resume the rotation, on every TV
///   ▲ / ▼                   sound on/off (this TV)
///   Click (select)          show/hide the info panel
///   Back / Menu             close the panel, or leave the app
struct RootView: View {
    @Environment(AppModel.self) private var model
    @FocusState private var boardFocused: Bool

    var body: some View {
        @Bindable var model = model
        ZStack {
            Color.black.ignoresSafeArea()

            BoardView(show: model.show, clockOffset: model.clockOffset)
                .padding(48)
                .contentShape(Rectangle())
                .focusable(!model.showInfo)
                .focused($boardFocused)
                .focusEffectDisabled()
                .onMoveCommand(perform: handleMove)
                .onPlayPauseCommand { model.command("toggle") }
                .onTapGesture { model.showInfo = true }

            StatusBadges()
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)
                .padding(40)
                .allowsHitTesting(false)

            if let toast = model.toast {
                ToastView(text: toast)
                    .frame(maxHeight: .infinity, alignment: .top)
                    .padding(.top, 50)
                    .transition(.move(edge: .top).combined(with: .opacity))
                    .allowsHitTesting(false)
            }

            if model.showInfo {
                InfoPanel()
                    .transition(.opacity)
            }
        }
        .animation(.easeInOut(duration: 0.25), value: model.toast)
        .animation(.easeInOut(duration: 0.25), value: model.showInfo)
        .onAppear {
            UIApplication.shared.isIdleTimerDisabled = true // keep the screensaver away
            boardFocused = true
            model.start()
        }
        .onChange(of: model.showInfo) { _, shown in
            if !shown { boardFocused = true }
        }
        .fullScreenCover(isPresented: $model.showPicker) {
            ServerPickerView()
                .environment(model)
        }
    }

    private func handleMove(_ direction: MoveCommandDirection) {
        switch direction {
        case .left: model.command("prev")
        case .right: model.command("next")
        case .up, .down: model.toggleMute()
        @unknown default: break
        }
    }
}

/// Small persistent indicators in the corner.
struct StatusBadges: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        HStack(spacing: 18) {
            if model.hasTarget && !model.isConnected {
                Label("Reconnecting", systemImage: "wifi.exclamationmark")
            }
            if model.status.paused {
                Image(systemName: "pause.fill")
            }
            if model.muted {
                Image(systemName: "speaker.slash.fill")
            }
        }
        .font(.system(size: 22, weight: .semibold))
        .foregroundStyle(.white.opacity(0.35))
    }
}

struct ToastView: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.system(size: 28, weight: .semibold))
            .padding(.horizontal, 32)
            .padding(.vertical, 14)
            .background(.ultraThinMaterial, in: Capsule())
    }
}
