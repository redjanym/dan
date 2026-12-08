import AppKit
import Combine
import DanKit
import SwiftUI

/// The app's state: the socket server, the inbox, playback and replies.
@MainActor
final class AppModel: ObservableObject {
    enum IconState {
        case offline, idle, unread, speaking, listening
    }

    @Published private(set) var inbox: Inbox
    @Published private(set) var serverError: String?
    @Published private(set) var notice: String?
    /// Messages whose automatic playback was held because the microphone
    /// was in use (probably a call).
    @Published private(set) var heldForCall: Set<String> = []
    /// Text typed in the popover's reply field.
    @Published var draft = ""
    /// Whether the popover shows settings instead of messages.
    @Published var showingSettings = false
    /// The message the reply field answers; nil picks automatically.
    @Published var replyFocus: String?
    /// Where the reply being recorded goes.
    @Published private(set) var recordingDestination: ReplyDestination?

    let speech = SpeechPlayer()
    let recorder = VoiceRecorder()
    let socketPath: String

    /// A new message arrived (show the notice).
    var onAnnounce: (@MainActor (InboxMessage) -> Void)?
    /// A message no longer needs attention (hide its notice).
    var onDismiss: (@MainActor (String) -> Void)?
    /// Recording started for a reply to this message (if any).
    var onListening: (@MainActor (String?) -> Void)?

    private var server: BridgeServer?
    private var events: Task<Void, Never>?
    private var cancellables: Set<AnyCancellable> = []
    private var replyCounter = 0

    init() {
        Preferences.registerDefaults()
        socketPath = Preferences.socketPath
        inbox = Inbox(appIdentifier: "Dan/\(AppInfo.version)")
        // Re-render anything that observes the model when playback or
        // recording state changes.
        speech.objectWillChange
            .sink { [weak self] _ in self?.objectWillChange.send() }
            .store(in: &cancellables)
        recorder.objectWillChange
            .sink { [weak self] _ in self?.objectWillChange.send() }
            .store(in: &cancellables)
    }

    // MARK: - Lifecycle

    /// Starts listening for CLI sessions. Returns the error, if any.
    @discardableResult
    func start() -> BridgeError? {
        let server = BridgeServer(path: socketPath)
        do {
            try server.start()
        } catch let error as BridgeError {
            serverError = error.description
            return error
        } catch {
            serverError = error.localizedDescription
            return .system("start", 0)
        }
        self.server = server
        serverError = nil
        events = Task { [weak self] in
            for await event in server.events {
                self?.handle(event)
            }
        }
        return nil
    }

    func stop() {
        events?.cancel()
        server?.stop()
        speech.stop()
    }

    // MARK: - Derived state

    var isRecording: Bool { recorder.isRecording }

    var iconState: IconState {
        if recorder.isRecording { return .listening }
        if speech.speakingID != nil { return .speaking }
        if serverError != nil { return .offline }
        if !inbox.awaitingReply.isEmpty || !inbox.unplayed.isEmpty { return .unread }
        if inbox.connectedSessions.isEmpty { return .offline }
        return .idle
    }

    var statusSummary: String {
        if let serverError { return "Dan — not listening: \(serverError)" }
        let sessions = inbox.connectedSessions.count
        let waiting = inbox.awaitingReply.count
        var parts = [sessions == 0 ? "no dan session connected" : sessions == 1 ? "1 session connected" : "\(sessions) sessions connected"]
        if waiting > 0 { parts.append(waiting == 1 ? "1 question waiting" : "\(waiting) questions waiting") }
        return "Dan — " + parts.joined(separator: ", ")
    }

    /// The session a reply would go to right now.
    var replySession: SessionState? {
        let destination = recordingDestination ?? inbox.replyDestination(preferred: replyFocus)
        return destination.flatMap { inbox.sessions[$0.sessionID] }
    }

    // MARK: - Bridge events

    private func handle(_ event: BridgeEvent) {
        for effect in inbox.handle(event) {
            switch effect {
            case .send(let envelope, let connection):
                send(envelope, to: connection)
            case .announce(let message):
                announce(message)
            case .dismiss(let id):
                if speech.speakingID == id { speech.stop() }
                onDismiss?(id)
            }
        }
    }

    private func send(_ envelope: Envelope, to connection: ConnectionID) {
        guard let server else { return }
        DispatchQueue.global(qos: .userInitiated).async {
            server.send(envelope, to: connection)
        }
    }

    private func announce(_ message: InboxMessage) {
        let busy = recorder.isRecording
        let onCall = Preferences.holdWhileMicInUse && !busy && MicMonitor.isInputInUse()
        let autoPlay = Preferences.autoPlay && !busy && !onCall
        if Preferences.autoPlay && onCall {
            heldForCall.insert(message.id)
        }
        if Preferences.chime && !busy && !onCall {
            NSSound(named: "Glass")?.play()
        }
        if Preferences.edgeGlow {
            EdgeGlow.flash()
        }
        onAnnounce?(message)
        if autoPlay {
            play(message.id)
        }
    }

    // MARK: - Playback

    func play(_ id: String) {
        guard let message = inbox.message(withID: id), !recorder.isRecording else { return }
        inbox.markPlayed(id)
        heldForCall.remove(id)
        speech.speak(spokenText(for: message), id: id)
    }

    func togglePlayback(_ id: String) {
        if speech.speakingID == id {
            speech.stop()
        } else {
            play(id)
        }
    }

    func playLatest() {
        if let message = inbox.awaitingReply.last ?? inbox.messages.last {
            play(message.id)
        }
    }

    func stopSpeaking() {
        speech.stop()
    }

    func testVoice() {
        speech.speak("Hi, I'm Dan. I'll read your agent's questions and updates out loud, and you can answer me by voice.", id: "voice-test")
    }

    func spokenText(for message: InboxMessage) -> String {
        guard let session = inbox.session(for: message) else { return message.text }
        if Preferences.announceSession || inbox.connectedSessions.count > 1 {
            return "\(session.displayName). \(message.text)"
        }
        return message.text
    }

    func popoverOpened() {
        inbox.markAllPlayed()
    }

    func clearHistory() {
        speech.stop()
        inbox.clearHistory()
        heldForCall.removeAll()
    }

    // MARK: - Replies

    func toggleRecording(for messageID: String? = nil) {
        if recorder.isRecording {
            finishRecording(send: true)
        } else {
            startRecording(for: messageID)
        }
    }

    func startRecording(for messageID: String? = nil) {
        guard !recorder.isRecording else { return }
        guard let destination = inbox.replyDestination(preferred: messageID ?? replyFocus) else {
            show("No agent is connected. Start one with dan in a terminal.")
            return
        }
        speech.stop()
        notice = nil
        recordingDestination = destination
        onListening?(destination.messageID)
        Task {
            do {
                try await recorder.start(
                    localeIdentifier: Preferences.recognitionLocale,
                    silenceTimeout: Preferences.autoSend ? Preferences.silenceSeconds : nil
                ) { [weak self] in
                    self?.finishRecording(send: true)
                }
                if Preferences.chime { NSSound(named: "Pop")?.play() }
            } catch {
                recordingDestination = nil
                show(error.localizedDescription)
                if let id = destination.messageID { onDismiss?(id) }
            }
        }
    }

    func finishRecording(send: Bool) {
        guard recorder.isRecording else { return }
        let destination = recordingDestination
        Task {
            let text = await recorder.stop()
            recordingDestination = nil
            guard send, let destination else {
                if let id = destination?.messageID { onDismiss?(id) }
                return
            }
            guard !text.isEmpty else {
                show("I didn't catch that. Try again, or type your reply.")
                return
            }
            sendReply(text, source: DanProtocol.Source.voice, to: destination)
        }
    }

    func sendDraft() {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        guard let destination = inbox.replyDestination(preferred: replyFocus) else {
            show("No agent is connected.")
            return
        }
        if sendReply(text, source: DanProtocol.Source.text, to: destination) {
            draft = ""
            replyFocus = nil
        }
    }

    @discardableResult
    func sendReply(_ text: String, source: String, to destination: ReplyDestination) -> Bool {
        replyCounter += 1
        guard let result = inbox.reply(text, source: source, to: destination, replyID: "r-\(replyCounter)") else {
            show("That session has ended.")
            return false
        }
        let (envelope, connection) = result
        send(envelope, to: connection)
        notice = nil
        if let id = destination.messageID {
            heldForCall.remove(id)
            onDismiss?(id)
        }
        if Preferences.chime { NSSound(named: "Bottle")?.play() }
        return true
    }

    private func show(_ message: String) {
        notice = message
    }

    func clearNotice() {
        notice = nil
    }
}
