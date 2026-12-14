import AVFoundation

/// Plays the recorded split-flap clatter (from a real board), scheduled
/// against the audio clock so it starts exactly with the animation.
@MainActor
final class SoundPlayer {
    private var player: AVAudioPlayer?

    init() {
        try? AVAudioSession.sharedInstance().setCategory(.ambient)
        try? AVAudioSession.sharedInstance().setActive(true)
        if let url = Bundle.main.url(forResource: "flap", withExtension: "mp3") {
            player = try? AVAudioPlayer(contentsOf: url)
            player?.volume = 0.8
            player?.prepareToPlay()
        }
    }

    /// Plays the clip `delayMs` from now.
    func play(inMs delayMs: Double) {
        guard let player else { return }
        if player.isPlaying { player.stop() }
        player.currentTime = 0
        player.play(atTime: player.deviceCurrentTime + max(0, delayMs) / 1000)
    }

    func stop() { player?.stop() }
}
