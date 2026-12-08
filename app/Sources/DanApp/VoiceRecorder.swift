import AVFoundation
import Foundation
import os
import Speech

/// Voice logs: `log stream --predicate 'subsystem == "io.github.redjanym.dan"' --level debug`
let voiceLog = Logger(subsystem: "io.github.redjanym.dan", category: "voice")

/// Records a spoken reply and transcribes it, on device when the language
/// supports it.
@MainActor
final class VoiceRecorder: ObservableObject {
    enum Failure: LocalizedError {
        case speechDenied, speechRestricted, microphoneDenied, recognizerUnavailable, noMicrophone

        var errorDescription: String? {
            switch self {
            case .speechDenied:
                return "Speech recognition is off for Dan. Allow it in Privacy & Security › Speech Recognition."
            case .speechRestricted:
                return "Speech recognition is blocked on this Mac, for example by your organization's settings."
            case .microphoneDenied:
                return "Dan can't use the microphone. Allow it in Privacy & Security › Microphone."
            case .recognizerUnavailable:
                return "Speech recognition isn't available. Check that Dictation is on in Keyboard settings."
            case .noMicrophone:
                return "No microphone found. Choose an input in Sound settings."
            }
        }

        /// The System Settings pane that fixes it.
        var settingsURL: URL? {
            switch self {
            case .speechDenied, .speechRestricted: return SettingsPane.speechRecognition
            case .microphoneDenied: return SettingsPane.microphone
            case .recognizerUnavailable: return SettingsPane.dictation
            case .noMicrophone: return SettingsPane.sound
            }
        }
    }

    @Published private(set) var isRecording = false
    @Published private(set) var transcript = ""
    /// Input level, 0…1, for meters and the orb.
    @Published private(set) var level: Float = 0
    /// Why recognition ended early, if it failed before anything was heard.
    private(set) var recognitionError: String?
    /// The loudest raw input level of the last recording. Near zero means the
    /// microphone delivered only silence.
    private(set) var peakLevel: Float = 0

    private let engine = AVAudioEngine()
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var task: SFSpeechRecognitionTask?
    private var gotFinal = false
    private var stopping = false
    private var monitor: Task<Void, Never>?
    private var lastChange = Date()
    private var startedAt = Date()
    private var onAutoFinish: (@MainActor () -> Void)?

    nonisolated static func requestPermissions() async -> (microphone: Bool, speech: SFSpeechRecognizerAuthorizationStatus) {
        let speech: SFSpeechRecognizerAuthorizationStatus = await withCheckedContinuation { continuation in
            SFSpeechRecognizer.requestAuthorization { status in
                continuation.resume(returning: status)
            }
        }
        let microphone = await AVCaptureDevice.requestAccess(for: .audio)
        return (microphone, speech)
    }

    /// Starts listening. `onAutoFinish` is called when the speaker goes quiet
    /// (after `silenceTimeout`), when recognition ends on its own, or after a
    /// long pause with nothing said.
    func start(localeIdentifier: String, silenceTimeout: TimeInterval?, onAutoFinish: @escaping @MainActor () -> Void) async throws {
        guard !isRecording else { return }
        recognitionError = nil
        peakLevel = 0
        let permissions = await Self.requestPermissions()
        voiceLog.info("permissions: speech=\(permissions.speech.rawValue, privacy: .public) microphone=\(permissions.microphone, privacy: .public)")
        switch permissions.speech {
        case .authorized: break
        case .restricted: throw Failure.speechRestricted
        default: throw Failure.speechDenied
        }
        guard permissions.microphone else { throw Failure.microphoneDenied }

        let locale = localeIdentifier.isEmpty ? Locale.current : Locale(identifier: localeIdentifier)
        guard let recognizer = SFSpeechRecognizer(locale: locale) ?? SFSpeechRecognizer() else {
            voiceLog.error("no recognizer for \(locale.identifier, privacy: .public)")
            throw Failure.recognizerUnavailable
        }
        voiceLog.info("recognizer \(recognizer.locale.identifier, privacy: .public): available=\(recognizer.isAvailable, privacy: .public) onDevice=\(recognizer.supportsOnDeviceRecognition, privacy: .public)")
        guard recognizer.isAvailable else { throw Failure.recognizerUnavailable }

        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        request.addsPunctuation = true
        if recognizer.supportsOnDeviceRecognition {
            request.requiresOnDeviceRecognition = true
        }

        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        voiceLog.info("input format: \(format.sampleRate, privacy: .public) Hz, \(format.channelCount, privacy: .public) channels")
        guard format.sampleRate > 0, format.channelCount > 0 else { throw Failure.noMicrophone }
        input.removeTap(onBus: 0)
        input.installTap(onBus: 0, bufferSize: 1024, format: format, block: Self.makeTap(request: request) { [weak self] level in
            Task { @MainActor in self?.updateLevel(level) }
        })
        engine.prepare()
        do {
            try engine.start()
        } catch {
            voiceLog.error("audio engine failed to start: \(error.localizedDescription, privacy: .public)")
            input.removeTap(onBus: 0)
            throw error
        }
        voiceLog.info("listening")

        self.request = request
        self.onAutoFinish = onAutoFinish
        transcript = ""
        gotFinal = false
        stopping = false
        startedAt = Date()
        lastChange = Date()
        isRecording = true
        task = recognizer.recognitionTask(with: request, resultHandler: Self.makeResultHandler { [weak self] text, isFinal, error in
            Task { @MainActor in self?.update(text: text, isFinal: isFinal, error: error) }
        })
        startMonitor(silenceTimeout: silenceTimeout)
    }

    /// Stops listening and returns the transcript.
    func stop() async -> String {
        guard isRecording, !stopping else { return "" }
        stopping = true
        monitor?.cancel()
        engine.stop()
        engine.inputNode.removeTap(onBus: 0)
        request?.endAudio()
        // Give the recognizer a moment to deliver its final result.
        var waited = 0
        while !gotFinal && waited < 24 {
            try? await Task.sleep(nanoseconds: 50_000_000)
            waited += 1
        }
        task?.cancel()
        task = nil
        request = nil
        onAutoFinish = nil
        isRecording = false
        stopping = false
        level = 0
        voiceLog.info("stopped: \(self.transcript.count, privacy: .public) characters, peak level \(self.peakLevel, privacy: .public)")
        return transcript.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    // MARK: - Internals

    private func update(text: String?, isFinal: Bool, error: String?) {
        if let text, text != transcript {
            transcript = text
            lastChange = Date()
        }
        if let error, !stopping {
            voiceLog.error("recognition failed: \(error, privacy: .public)")
            if transcript.isEmpty { recognitionError = error }
        }
        if isFinal {
            gotFinal = true
            if isRecording && !stopping {
                onAutoFinish?()
            }
        }
    }

    private func updateLevel(_ raw: Float) {
        guard isRecording else { return }
        peakLevel = max(peakLevel, raw)
        let scaled = min(1, raw * 9)
        if abs(scaled - level) > 0.02 {
            level = scaled
        }
    }

    private func startMonitor(silenceTimeout: TimeInterval?) {
        monitor?.cancel()
        monitor = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 250_000_000)
                guard let self, self.isRecording, !self.stopping else { return }
                let now = Date()
                let quiet = now.timeIntervalSince(self.lastChange)
                let spoken = !self.transcript.isEmpty
                let silenceDone = silenceTimeout.map { spoken && quiet >= $0 } ?? false
                let nothingSaid = !spoken && quiet >= 15
                let tooLong = now.timeIntervalSince(self.startedAt) >= 180
                if silenceDone || nothingSaid || tooLong {
                    self.onAutoFinish?()
                    return
                }
            }
        }
    }

    // The audio tap and recognition callbacks run on background queues, so
    // they are built outside the main actor.

    nonisolated private static func makeTap(
        request: SFSpeechAudioBufferRecognitionRequest,
        level: @escaping @Sendable (Float) -> Void
    ) -> AVAudioNodeTapBlock {
        return { buffer, _ in
            request.append(buffer)
            level(rms(of: buffer))
        }
    }

    nonisolated private static func makeResultHandler(
        _ forward: @escaping @Sendable (String?, Bool, String?) -> Void
    ) -> (SFSpeechRecognitionResult?, Error?) -> Void {
        return { result, error in
            let failure = error.map { error -> String in
                let ns = error as NSError
                return "\(ns.localizedDescription) (\(ns.domain) \(ns.code))"
            }
            forward(result?.bestTranscription.formattedString, (result?.isFinal ?? false) || error != nil, failure)
        }
    }

    nonisolated private static func rms(of buffer: AVAudioPCMBuffer) -> Float {
        guard let samples = buffer.floatChannelData?[0] else { return 0 }
        let count = Int(buffer.frameLength)
        guard count > 0 else { return 0 }
        var sum: Float = 0
        for i in 0..<count {
            sum += samples[i] * samples[i]
        }
        return (sum / Float(count)).squareRoot()
    }
}

/// Deep links into System Settings.
enum SettingsPane {
    static let microphone = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone")
    static let speechRecognition = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_SpeechRecognition")
    static let dictation = URL(string: "x-apple.systempreferences:com.apple.preference.keyboard?Dictation")
    static let sound = URL(string: "x-apple.systempreferences:com.apple.preference.sound?input")
}
