import AppKit
import DanKit
import SwiftUI

/// Something that stopped a voice reply, with the System Settings pane that
/// fixes it.
struct NoticeProblem {
    var text: String
    var settings: URL?
}

/// The small glowing pill that drops out of the menu bar when an agent has
/// something to say. It never takes focus from the app you're working in.
@MainActor
final class NoticeController {
    static let size = NSSize(width: 440, height: 116)

    private let model: AppModel
    private let anchor: @MainActor () -> NSRect?
    private var panel: NoticePanel?
    private var messageID: String?
    private var problem: NoticeProblem?
    private var hovering = false
    private var deadline = Date()
    private var watcher: Task<Void, Never>?
    private var generation = 0

    init(model: AppModel, anchor: @escaping @MainActor () -> NSRect?) {
        self.model = model
        self.anchor = anchor
    }

    /// Shows the notice for a message (or the listening state when nil).
    func show(messageID: String?) {
        present(messageID: messageID, problem: nil, seconds: Preferences.noticeSeconds)
    }

    /// Shows why a voice reply didn't work.
    func show(problem text: String, settings: URL?) {
        present(messageID: nil, problem: NoticeProblem(text: text, settings: settings),
                seconds: max(Preferences.noticeSeconds, 12))
    }

    private func present(messageID: String?, problem: NoticeProblem?, seconds: TimeInterval) {
        self.messageID = messageID
        self.problem = problem
        generation += 1
        let panel = self.panel ?? NoticePanel(size: Self.size)
        self.panel = panel

        let view = NoticeView(
            messageID: messageID,
            problem: problem,
            onHover: { [weak self] inside in self?.hovering = inside },
            onClose: { [weak self] in self?.hide() }
        ).environmentObject(model)
        let host = FirstMouseHostingView(rootView: AnyView(view))
        host.frame = NSRect(origin: .zero, size: Self.size)
        panel.contentView = host
        position(panel)

        if !panel.isVisible {
            panel.alphaValue = 0
        }
        panel.orderFrontRegardless()
        NSAnimationContext.runAnimationGroup { context in
            context.duration = 0.18
            panel.animator().alphaValue = 1
        }
        deadline = Date().addingTimeInterval(seconds)
        watch()
    }

    /// Hides the notice if it is showing this message.
    func dismiss(ifShowing id: String) {
        guard problem == nil, messageID == id, !model.isListening else { return }
        hide()
    }

    func hide() {
        watcher?.cancel()
        watcher = nil
        guard let panel, panel.isVisible else { return }
        generation += 1
        let current = generation
        Task { @MainActor in
            await fade(panel, to: 0, duration: 0.25)
            guard current == self.generation else { return }  // shown again meanwhile
            panel.orderOut(nil)
            panel.contentView = nil
            self.messageID = nil
            self.problem = nil
        }
    }

    /// Keeps the notice up while it is being spoken, recorded into or hovered,
    /// and hides it a few seconds after that.
    private func watch() {
        watcher?.cancel()
        watcher = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 300_000_000)
                guard let self else { return }
                if self.messageID == nil, self.problem == nil, !self.model.isListening {
                    // A voice reply that wasn't for a particular message
                    // ended: nothing left to show.
                    self.hide()
                    return
                }
                if self.isBusy || self.hovering {
                    self.deadline = max(self.deadline, Date().addingTimeInterval(3))
                } else if Date() >= self.deadline {
                    self.hide()
                    return
                }
            }
        }
    }

    private var isBusy: Bool {
        (problem == nil && model.isListening) || (messageID != nil && model.speech.speakingID == messageID)
    }

    private func position(_ panel: NSPanel) {
        let size = Self.size
        // The pill's glow padding lets it tuck slightly under the menu bar.
        let overlap: CGFloat = 14
        var frame = NSRect(origin: .zero, size: size)
        if let anchor = anchor(), anchor.width > 0,
           let screen = NSScreen.screens.first(where: { $0.frame.intersects(anchor) }) ?? NSScreen.main {
            let visible = screen.visibleFrame
            frame.origin.x = min(max(anchor.midX - size.width / 2, visible.minX + 4), visible.maxX - size.width - 4)
            frame.origin.y = min(anchor.minY, visible.maxY) - size.height + overlap
        } else if let screen = NSScreen.main {
            let visible = screen.visibleFrame
            frame.origin.x = visible.midX - size.width / 2
            frame.origin.y = visible.maxY - size.height + overlap
        }
        panel.setFrame(frame, display: true)
    }
}

final class NoticePanel: NSPanel {
    init(size: NSSize) {
        super.init(
            contentRect: NSRect(origin: .zero, size: size),
            styleMask: [.borderless, .nonactivatingPanel],
            backing: .buffered, defer: false)
        isFloatingPanel = true
        level = .statusBar
        isOpaque = false
        backgroundColor = .clear
        hasShadow = false
        hidesOnDeactivate = false
        isMovable = false
        isReleasedWhenClosed = false
        becomesKeyOnlyIfNeeded = true
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

/// Lets buttons react to the first click even though the panel never
/// becomes key.
final class FirstMouseHostingView<Content: View>: NSHostingView<Content> {
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

struct NoticeView: View {
    @EnvironmentObject private var model: AppModel
    let messageID: String?
    let problem: NoticeProblem?
    let onHover: @MainActor (Bool) -> Void
    let onClose: @MainActor () -> Void
    @State private var appeared = false

    private var message: InboxMessage? {
        messageID.flatMap { model.inbox.message(withID: $0) }
    }

    private var session: SessionState? {
        if let message { return model.inbox.session(for: message) }
        return model.replySession
    }

    private var listening: Bool { problem == nil && model.isListening }
    private var speaking: Bool { messageID != nil && model.speech.speakingID == messageID }
    private var glowColors: [Color] {
        if problem != nil { return Palette.warning }
        return listening ? Palette.listening : Palette.siri
    }

    var body: some View {
        HStack(spacing: 12) {
            if problem != nil {
                Image(systemName: "mic.slash.fill")
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundColor(Palette.orange)
                    .frame(width: 40, height: 40)
                    .background(Circle().fill(Palette.orange.opacity(0.16)))
            } else {
                OrbView(mode: listening ? .listening : (speaking ? .speaking : .idle), level: model.recorder.level)
                    .frame(width: 40, height: 40)
            }
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(headline)
                        .font(.system(size: 11, weight: .bold))
                        .foregroundColor(accent)
                    if let session {
                        Text("\(session.agentLabel) · \(session.displayName)")
                            .font(.system(size: 11))
                            .foregroundColor(.white.opacity(0.55))
                            .lineLimit(1)
                    }
                }
                Text(bodyText)
                    .font(.system(size: problem == nil ? 13 : 12))
                    .foregroundColor(.white.opacity(0.94))
                    .lineLimit(problem == nil ? 2 : 3)
                    .truncationMode(listening ? .head : .tail)
            }
            Spacer(minLength: 4)
            controls
        }
        .padding(.leading, 12)
        .padding(.trailing, 10)
        .frame(width: NoticeController.size.width - 48, height: 70)
        .background(
            RoundedRectangle(cornerRadius: 26, style: .continuous)
                .fill(Color.black.opacity(0.84))
        )
        .overlay(GlowBorder(cornerRadius: 26, lineWidth: 1.5, colors: glowColors))
        .background(
            GlowBorder(cornerRadius: 26, lineWidth: 10, colors: glowColors)
                .blur(radius: 14)
                .opacity(0.9)
        )
        .onHover { onHover($0) }
        .scaleEffect(appeared ? 1 : 0.55, anchor: .top)
        .offset(y: appeared ? 0 : -24)
        .opacity(appeared ? 1 : 0)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .environment(\.colorScheme, .dark)
        .onAppear {
            withAnimation(.spring(response: 0.45, dampingFraction: 0.72)) {
                appeared = true
            }
        }
    }

    private var headline: String {
        if problem != nil { return "VOICE REPLY" }
        if listening { return model.isRecording ? "LISTENING" : "STARTING" }
        guard let message else { return "DAN" }
        var label: String
        switch message.kind {
        case .question: label = "QUESTION"
        case .update: label = "UPDATE"
        case .verdict: label = "DONE"
        case .error: label = "PROBLEM"
        }
        if model.heldForCall.contains(message.id) {
            label += " · HELD WHILE YOU'RE ON A CALL"
        }
        return label
    }

    private var bodyText: String {
        if let problem { return problem.text }
        if listening {
            guard model.isRecording else { return "Starting the microphone…" }
            return model.recorder.transcript.isEmpty ? "Speak your reply…" : model.recorder.transcript
        }
        return message?.text ?? ""
    }

    private var accent: Color {
        if problem != nil { return Palette.orange }
        if listening { return Palette.red }
        switch message?.kind {
        case .question?: return Palette.pink
        case .verdict?: return Color.green
        case .error?: return Palette.orange
        default: return Palette.cyan
        }
    }

    @ViewBuilder private var controls: some View {
        HStack(spacing: 6) {
            if let problem {
                if let url = problem.settings {
                    PillButton(symbol: "gearshape.fill", help: "Open System Settings", prominent: true) {
                        _ = NSWorkspace.shared.open(url)
                        onClose()
                    }
                }
                PillButton(symbol: "xmark", help: "Dismiss") {
                    onClose()
                }
            } else if listening {
                if model.isRecording {
                    PillButton(symbol: "paperplane.fill", help: "Send reply", prominent: true) {
                        model.finishRecording(send: true)
                    }
                }
                PillButton(symbol: "xmark", help: "Cancel") {
                    model.finishRecording(send: false)
                }
            } else {
                if let message {
                    PillButton(symbol: speaking ? "stop.fill" : "play.fill", help: speaking ? "Stop" : "Listen") {
                        model.togglePlayback(message.id)
                    }
                    if model.inbox.sessions[message.sessionID]?.isConnected == true {
                        PillButton(symbol: "mic.fill", help: "Reply by voice", prominent: message.awaitsReply) {
                            model.startRecording(for: message.id)
                        }
                    }
                }
                PillButton(symbol: "xmark", help: "Dismiss") {
                    onClose()
                }
            }
        }
    }
}

struct PillButton: View {
    let symbol: String
    let help: String
    var prominent = false
    let action: @MainActor () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 11, weight: .bold))
                .foregroundColor(.white)
                .frame(width: 28, height: 28)
                .background(
                    Circle().fill(prominent
                        ? AnyShapeStyle(Palette.accentGradient)
                        : AnyShapeStyle(Color.white.opacity(hovering ? 0.24 : 0.13)))
                )
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .help(help)
        .onHover { hovering = $0 }
    }
}
