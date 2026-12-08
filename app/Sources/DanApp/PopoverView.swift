import AppKit
import DanKit
import SwiftUI

/// The window that opens from the menu bar icon.
struct PopoverView: View {
    static let width: CGFloat = 380
    static let height: CGFloat = 580

    @EnvironmentObject private var model: AppModel

    var body: some View {
        VStack(spacing: 0) {
            HeaderView()
            Divider()
            if model.showingSettings {
                SettingsView()
            } else {
                SessionsList()
                InboxList()
                    .frame(maxHeight: .infinity)
                Divider()
                ReplyComposer()
            }
            Divider()
            FooterView()
        }
        .frame(width: Self.width, height: Self.height)
    }
}

private struct HeaderView: View {
    @EnvironmentObject private var model: AppModel
    @AppStorage(PrefKey.autoPlay) private var autoPlay = true

    var body: some View {
        HStack(spacing: 10) {
            OrbView(mode: model.isListening ? .listening : (model.speech.speakingID != nil ? .speaking : .idle), level: model.recorder.level)
                .frame(width: 28, height: 28)
            VStack(alignment: .leading, spacing: 1) {
                Text("Dan").font(.system(size: 14, weight: .semibold))
                ConnectionBadge()
            }
            Spacer()
            Button {
                autoPlay.toggle()
            } label: {
                Image(systemName: autoPlay ? "speaker.wave.2.fill" : "speaker.slash.fill")
                    .frame(width: 22, height: 22)
            }
            .buttonStyle(.borderless)
            .help(autoPlay ? "Messages play as they arrive. Click to only notify." : "Messages wait for you. Click to play them as they arrive.")
            Button {
                model.showingSettings.toggle()
            } label: {
                Image(systemName: model.showingSettings ? "tray.full" : "gearshape")
                    .frame(width: 22, height: 22)
            }
            .buttonStyle(.borderless)
            .help(model.showingSettings ? "Messages" : "Settings")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
    }
}

/// "Connected · 2 sessions" / "No CLI connected".
struct ConnectionBadge: View {
    @EnvironmentObject private var model: AppModel

    var body: some View {
        let count = model.inbox.connectedSessions.count
        HStack(spacing: 5) {
            Circle()
                .fill(model.serverError != nil ? Color.red : (count > 0 ? Color.green : Color.gray))
                .frame(width: 7, height: 7)
            Text(label(count))
                .font(.system(size: 11))
                .foregroundColor(.secondary)
        }
        .help(model.statusSummary)
    }

    private func label(_ count: Int) -> String {
        if model.serverError != nil { return "Not listening" }
        switch count {
        case 0: return "No CLI connected"
        case 1: return "Connected · 1 session"
        default: return "Connected · \(count) sessions"
        }
    }
}

private struct SessionsList: View {
    @EnvironmentObject private var model: AppModel

    var body: some View {
        let sessions = model.inbox.connectedSessions
        if !sessions.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(sessions) { session in
                    HStack(spacing: 8) {
                        Circle()
                            .fill(color(for: session.state))
                            .frame(width: 6, height: 6)
                        Text("\(session.agentLabel) · \(session.displayName)")
                            .font(.system(size: 12, weight: .medium))
                            .lineLimit(1)
                        Text(describe(session))
                            .font(.system(size: 11))
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        Spacer(minLength: 0)
                    }
                    .help(session.info.cwd ?? session.displayName)
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 8)
            .background(Color.primary.opacity(0.03))
            Divider()
        }
    }

    private func color(for state: String) -> Color {
        switch state {
        case "working": return Palette.blue
        case "waiting": return Palette.pink
        default: return Color.gray
        }
    }

    private func describe(_ session: SessionState) -> String {
        switch session.state {
        case "working": return session.note.map { "working · \($0)" } ?? "working…"
        case "waiting": return "waiting for you"
        default: return session.state
        }
    }
}

private struct InboxList: View {
    @EnvironmentObject private var model: AppModel

    var body: some View {
        if let error = model.serverError {
            MessageState(
                title: "Dan isn't listening",
                text: error,
                commands: [])
        } else if model.inbox.messages.isEmpty {
            MessageState(
                title: model.inbox.connectedSessions.isEmpty ? "Waiting for an agent" : "All quiet",
                text: "Start a session in your terminal and Dan will read out what the agent has to say. Answer by voice or type below.",
                commands: ["dan \"fix the failing tests\"", "brew install redjanym/tap/dan"])
        } else {
            ScrollView {
                LazyVStack(spacing: 8) {
                    ForEach(model.inbox.messages.reversed()) { message in
                        MessageRow(message: message)
                    }
                }
                .padding(12)
            }
        }
    }
}

private struct MessageState: View {
    let title: String
    let text: String
    let commands: [String]

    var body: some View {
        VStack(spacing: 10) {
            Spacer()
            OrbView(mode: .idle)
                .frame(width: 54, height: 54)
            Text(title).font(.headline)
            Text(text)
                .font(.callout)
                .foregroundColor(.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(commands, id: \.self) { command in
                CommandBox(command: command)
            }
            Spacer()
        }
        .padding(.horizontal, 24)
        .frame(maxWidth: .infinity)
    }
}

struct CommandBox: View {
    let command: String
    @State private var copied = false

    var body: some View {
        HStack {
            Text(command)
                .font(.system(size: 12, design: .monospaced))
                .textSelection(.enabled)
                .lineLimit(1)
            Spacer()
            Button {
                Pasteboard.copy(command)
                copied = true
                Task { @MainActor in
                    try? await Task.sleep(nanoseconds: 1_500_000_000)
                    copied = false
                }
            } label: {
                Image(systemName: copied ? "checkmark" : "doc.on.doc")
            }
            .buttonStyle(.borderless)
            .help("Copy")
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 7)
        .background(RoundedRectangle(cornerRadius: 7).fill(Color.primary.opacity(0.06)))
    }
}

private struct MessageRow: View {
    @EnvironmentObject private var model: AppModel
    let message: InboxMessage
    @State private var expanded = false

    var body: some View {
        let session = model.inbox.session(for: message)
        let speaking = model.speech.speakingID == message.id
        let connected = session?.isConnected == true
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                KindChip(kind: message.kind)
                Text(session.map { "\($0.agentLabel) · \($0.displayName)" } ?? "Session")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                if !connected {
                    Text("ended").font(.caption2).foregroundColor(.secondary.opacity(0.7))
                }
                Spacer()
                Text(message.receivedAt, format: .dateTime.hour().minute())
                    .font(.caption2)
                    .foregroundColor(.secondary)
            }
            Text(message.text)
                .font(.system(size: 13))
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            if let reply = message.reply {
                Label(reply, systemImage: "arrowshape.turn.up.left.fill")
                    .font(.caption)
                    .foregroundColor(.secondary)
            }
            HStack(spacing: 12) {
                Button {
                    model.togglePlayback(message.id)
                } label: {
                    Label(speaking ? "Stop" : "Listen", systemImage: speaking ? "stop.fill" : "play.fill")
                }
                if connected {
                    Button {
                        model.startRecording(for: message.id)
                    } label: {
                        Label("Reply", systemImage: "mic.fill")
                    }
                    Button {
                        model.replyFocus = message.id
                    } label: {
                        Label("Type", systemImage: "keyboard")
                    }
                }
                if message.detail != nil {
                    Button {
                        expanded.toggle()
                    } label: {
                        Label(expanded ? "Less" : "Details", systemImage: expanded ? "chevron.up" : "chevron.down")
                    }
                }
            }
            .buttonStyle(.borderless)
            .font(.caption)
            if expanded, let detail = message.detail {
                ScrollView {
                    Text(detail)
                        .font(.system(size: 11, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 180)
                .padding(8)
                .background(RoundedRectangle(cornerRadius: 6).fill(Color.primary.opacity(0.05)))
            }
        }
        .padding(10)
        .background(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .fill(Color.primary.opacity(message.awaitsReply ? 0.07 : 0.035))
        )
        .overlay(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .strokeBorder(Palette.accentGradient, lineWidth: 1.2)
                .opacity(message.awaitsReply && connected ? 1 : 0)
        )
    }
}

struct KindChip: View {
    let kind: MessageKind

    var body: some View {
        Text(label)
            .font(.system(size: 9, weight: .bold))
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .foregroundColor(color)
            .background(Capsule().fill(color.opacity(0.16)))
    }

    private var label: String {
        switch kind {
        case .question: return "QUESTION"
        case .update: return "UPDATE"
        case .verdict: return "DONE"
        case .error: return "PROBLEM"
        }
    }

    private var color: Color {
        switch kind {
        case .question: return Palette.pink
        case .update: return Palette.blue
        case .verdict: return Color.green
        case .error: return Palette.orange
        }
    }
}

private struct ReplyComposer: View {
    @EnvironmentObject private var model: AppModel
    @FocusState private var focused: Bool

    var body: some View {
        let session = model.replySession
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(session.map { "Reply to \($0.agentLabel) · \($0.displayName)" } ?? "No agent connected")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                Spacer()
                if model.replyFocus != nil {
                    Button("Clear target") { model.replyFocus = nil }
                        .buttonStyle(.borderless)
                        .font(.caption)
                }
            }
            if model.isListening {
                HStack(spacing: 10) {
                    OrbView(mode: .listening, level: model.recorder.level)
                        .frame(width: 26, height: 26)
                    Text(!model.isRecording ? "Starting the microphone…"
                         : model.recorder.transcript.isEmpty ? "Listening…" : model.recorder.transcript)
                        .font(.system(size: 12))
                        .lineLimit(3)
                        .truncationMode(.head)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Button("Send") { model.finishRecording(send: true) }
                        .keyboardShortcut(.defaultAction)
                        .disabled(!model.isRecording)
                    Button("Cancel") { model.finishRecording(send: false) }
                }
            } else {
                HStack(spacing: 8) {
                    TextField(session == nil ? "Start dan in a terminal first" : "Type a reply…", text: $model.draft, axis: .vertical)
                        .textFieldStyle(.roundedBorder)
                        .lineLimit(1...4)
                        .focused($focused)
                        .onSubmit { model.sendDraft() }
                        .disabled(session == nil)
                    Button {
                        model.toggleRecording()
                    } label: {
                        Image(systemName: "mic.fill")
                            .font(.system(size: 13, weight: .bold))
                            .foregroundColor(.white)
                            .frame(width: 30, height: 30)
                            .background(Circle().fill(Palette.accentGradient))
                    }
                    .buttonStyle(.plain)
                    .disabled(session == nil)
                    .opacity(session == nil ? 0.4 : 1)
                    .help(Preferences.hotKey == .off ? "Reply by voice" : "Reply by voice (\(Preferences.hotKey.label))")
                }
            }
            if let notice = model.notice {
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(notice)
                            .font(.caption)
                            .foregroundColor(.orange)
                            .fixedSize(horizontal: false, vertical: true)
                        if let url = model.noticeSettings {
                            Button("Open System Settings") { _ = NSWorkspace.shared.open(url) }
                                .buttonStyle(.link)
                                .font(.caption)
                        }
                    }
                    Spacer()
                    Button {
                        model.clearNotice()
                    } label: {
                        Image(systemName: "xmark").font(.caption2)
                    }
                    .buttonStyle(.borderless)
                }
            }
        }
        .padding(12)
        .onChange(of: model.replyFocus) { target in
            if target != nil { focused = true }
        }
    }
}

private struct FooterView: View {
    @EnvironmentObject private var model: AppModel

    var body: some View {
        HStack {
            Button("Clear") { model.clearHistory() }
                .disabled(model.inbox.messages.isEmpty)
            Spacer()
            Text("v\(AppInfo.version)")
                .font(.caption2)
                .foregroundColor(.secondary)
            Spacer()
            Button("Quit") { NSApp.terminate(nil) }
        }
        .buttonStyle(.borderless)
        .font(.caption)
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
    }
}
