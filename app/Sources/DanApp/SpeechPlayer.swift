import AVFoundation
import Foundation

/// Reads messages aloud with the system's text-to-speech voices.
@MainActor
final class SpeechPlayer: ObservableObject {
    /// The id of the message being spoken, if any.
    @Published private(set) var speakingID: String?

    private let synthesizer = AVSpeechSynthesizer()
    private let delegate = SpeechDelegate()
    private var current: ObjectIdentifier?

    init() {
        synthesizer.delegate = delegate
        delegate.onEnd = { [weak self] utterance in
            self?.ended(utterance)
        }
    }

    func speak(_ text: String, id: String) {
        stop()
        let utterance = AVSpeechUtterance(string: text)
        utterance.voice = Voices.selected()
        utterance.rate = Float(Preferences.speechRate)
        utterance.preUtteranceDelay = Preferences.chime ? 0.3 : 0.05
        utterance.postUtteranceDelay = 0.1
        current = ObjectIdentifier(utterance)
        speakingID = id
        synthesizer.speak(utterance)
    }

    func stop() {
        current = nil
        speakingID = nil
        if synthesizer.isSpeaking {
            synthesizer.stopSpeaking(at: .immediate)
        }
    }

    private func ended(_ utterance: ObjectIdentifier) {
        // Ignore the cancellation of an utterance we already replaced.
        guard utterance == current else { return }
        current = nil
        speakingID = nil
    }
}

/// AVSpeechSynthesizer calls its delegate on its own queue; this hops back
/// to the main actor.
final class SpeechDelegate: NSObject, AVSpeechSynthesizerDelegate {
    var onEnd: (@MainActor (ObjectIdentifier) -> Void)?

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        report(utterance)
    }

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didCancel utterance: AVSpeechUtterance) {
        report(utterance)
    }

    private func report(_ utterance: AVSpeechUtterance) {
        let id = ObjectIdentifier(utterance)
        let callback = onEnd
        Task { @MainActor in
            callback?(id)
        }
    }
}
