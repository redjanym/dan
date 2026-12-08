import AVFoundation
import Foundation
import Speech

/// Records a spoken reply and transcribes it, on device when the language
/// supports it.
@MainActor
final class VoiceRecorder: ObservableObject {
    enum Failure: LocalizedError {
        case speechDenied, microphoneDenied, recognizerUnavailable, noMicrophone

        var errorDescription: String? {
            switch self {
            case .speechDenied:
                return "Speech recognition is off for Dan. Allow it in System Settings › Privacy & Security › Speech Recognition."
            case .microphoneDenied:
                return "Dan can't use the microphone. Allow it in System Settings › Privacy & Security › Microphone."
            case .recognizerUnavailable:
                return "Speech recognition isn't available for this language right now."
            case .noMicrophone:
                return "No microphone found."
            }
        }
    }

    @Published private(set) var isRecording = false
    @Published private(set) var transcript = ""
    /// Input level, 0…1, for meters and the orb.
    @Published private(set) var level: Float = 0

    private let engine = AVAudioEngine()
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var task: SFSpeechRecognitionTask?
    private var gotFinal = false
    private var stopping = false
    private var monitor: Task<Void, Never>?
    private var lastChange = Date()
    private var startedAt = Date()
    private var onAutoFinish: (@MainActor () -> Void)?

    nonisolated static func requestPermissions() async -> (microphone: Bool, speech: Bool) {
        let speech: Bool = await withCheckedContinuation { continuation in
            SFSpeechRecognizer.requestAuthorization { status in
                continuation.resume(returning: status == .authorized)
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
        let permissions = await Self.requestPermissions()
        guard permissions.speech else { throw Failure.speechDenied }
        guard permissions.microphone else { throw Failure.microphoneDenied }

        let locale = localeIdentifier.isEmpty ? Locale.current : Locale(identifier: localeIdentifier)
        guard let recognizer = SFSpeechRecognizer(locale: locale) ?? SFSpeechRecognizer(), recognizer.isAvailable else {
            throw Failure.recognizerUnavailable
        }

        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        request.addsPunctuation = true
        if recognizer.supportsOnDeviceRecognition {
            request.requiresOnDeviceRecognition = true
        }

        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else { throw Failure.noMicrophone }
        input.removeTap(onBus: 0)
        input.installTap(onBus: 0, bufferSize: 1024, format: format, block: Self.makeTap(request: request) { [weak self] level in
            Task { @MainActor in self?.updateLevel(level) }
        })
        engine.prepare()
        do {
            try engine.start()
        } catch {
            input.removeTap(onBus: 0)
            throw error
        }

        self.request = request
        self.onAutoFinish = onAutoFinish
        transcript = ""
        gotFinal = false
        stopping = false
        startedAt = Date()
        lastChange = Date()
        isRecording = true
        task = recognizer.recognitionTask(with: request, resultHandler: Self.makeResultHandler { [weak self] text, isFinal in
            Task { @MainActor in self?.update(text: text, isFinal: isFinal) }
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
        return transcript.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    // MARK: - Internals

    private func update(text: String?, isFinal: Bool) {
        if let text, text != transcript {
            transcript = text
            lastChange = Date()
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
        _ forward: @escaping @Sendable (String?, Bool) -> Void
    ) -> (SFSpeechRecognitionResult?, Error?) -> Void {
        return { result, error in
            forward(result?.bestTranscription.formattedString, (result?.isFinal ?? false) || error != nil)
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
