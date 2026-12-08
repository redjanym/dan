import Foundation

/// A message from an agent, as shown in the app.
public struct InboxMessage: Identifiable, Equatable, Sendable {
    /// Unique across sessions: "<session id>/<message id>".
    public let id: String
    /// The id the CLI gave the message (unique within its session).
    public let remoteID: String
    public let sessionID: String
    public let kind: MessageKind
    public let title: String?
    public let text: String
    public let detail: String?
    public let expectsReply: Bool
    public let receivedAt: Date
    /// The human listened to (or read) it.
    public var played: Bool = false
    /// It no longer needs an answer: it was answered here or elsewhere, or a
    /// newer question replaced it.
    public var resolved: Bool
    /// What the human answered from the app, if anything.
    public var reply: String?

    public static func makeID(session: String, remote: String) -> String {
        "\(session)/\(remote)"
    }

    public var awaitsReply: Bool { expectsReply && !resolved }
}

/// A CLI session known to the app.
public struct SessionState: Identifiable, Equatable, Sendable {
    public var info: SessionInfo
    public var connection: ConnectionID?
    /// working, waiting, idle or ended.
    public var state: String
    /// What the agent is doing right now, e.g. "Bash: npm test".
    public var note: String?
    public var connectedAt: Date
    public var lastActivity: Date

    public var id: String { info.id }
    public var isConnected: Bool { connection != nil }

    public var displayName: String {
        if let name = info.name, !name.isEmpty { return name }
        if let cwd = info.cwd, !cwd.isEmpty { return (cwd as NSString).lastPathComponent }
        return "session"
    }

    public var agentLabel: String {
        switch info.agent?.lowercased() {
        case "claude": return "Claude"
        case "codex": return "Codex"
        case "dan": return "dan"
        case nil, "", "custom": return "Agent"
        case let other?: return other.prefix(1).uppercased() + other.dropFirst()
        }
    }
}

/// Where a reply goes: a session, and optionally the message it answers.
public struct ReplyDestination: Equatable, Sendable {
    public var sessionID: String
    public var messageID: String?

    public init(sessionID: String, messageID: String?) {
        self.sessionID = sessionID
        self.messageID = messageID
    }
}

/// What the app should do after the inbox processed an event.
public enum InboxEffect: Equatable, Sendable {
    /// Send an envelope on a connection.
    case send(Envelope, ConnectionID)
    /// A new message arrived: show the notice, maybe speak it.
    case announce(InboxMessage)
    /// A message was answered elsewhere: hide its notice.
    case dismiss(String)
}

/// The app's state machine, free of UI so it can be tested anywhere.
public struct Inbox: Sendable {
    public let appIdentifier: String
    public var messageLimit: Int
    /// Oldest first.
    public private(set) var messages: [InboxMessage] = []
    public private(set) var sessions: [String: SessionState] = [:]
    private var connections: [ConnectionID: String] = [:]

    public init(appIdentifier: String, messageLimit: Int = 200) {
        self.appIdentifier = appIdentifier
        self.messageLimit = messageLimit
    }

    // MARK: Queries

    public var connectedSessions: [SessionState] {
        sessions.values.filter(\.isConnected).sorted { $0.connectedAt < $1.connectedAt }
    }

    public func message(withID id: String) -> InboxMessage? {
        messages.last { $0.id == id }
    }

    public func session(for message: InboxMessage) -> SessionState? {
        sessions[message.sessionID]
    }

    /// Open questions from sessions that are still connected.
    public var awaitingReply: [InboxMessage] {
        messages.filter { $0.awaitsReply && sessions[$0.sessionID]?.isConnected == true }
    }

    /// Messages nobody has listened to or read yet.
    public var unplayed: [InboxMessage] {
        messages.filter { !$0.played && !$0.resolved }
    }

    /// The best place for a reply: the preferred message if its session is
    /// still connected, else the newest open question, else the newest
    /// message, else the most recently active session.
    public func replyDestination(preferred messageID: String? = nil) -> ReplyDestination? {
        func connected(_ sessionID: String) -> Bool { sessions[sessionID]?.isConnected == true }
        if let id = messageID, let m = message(withID: id), connected(m.sessionID) {
            return ReplyDestination(sessionID: m.sessionID, messageID: m.id)
        }
        if let m = messages.last(where: { $0.awaitsReply && connected($0.sessionID) }) {
            return ReplyDestination(sessionID: m.sessionID, messageID: m.id)
        }
        if let m = messages.last(where: { connected($0.sessionID) }) {
            return ReplyDestination(sessionID: m.sessionID, messageID: m.id)
        }
        if let s = connectedSessions.max(by: { $0.lastActivity < $1.lastActivity }) {
            return ReplyDestination(sessionID: s.id, messageID: nil)
        }
        return nil
    }

    // MARK: Mutations

    public mutating func markPlayed(_ id: String) {
        for i in messages.indices where messages[i].id == id {
            messages[i].played = true
        }
    }

    public mutating func markAllPlayed() {
        for i in messages.indices {
            messages[i].played = true
        }
    }

    public mutating func clearHistory() {
        messages.removeAll { !$0.awaitsReply }
        pruneSessions()
    }

    /// Records a reply and returns the envelope to send and where, or nil if
    /// the session is no longer connected.
    public mutating func reply(_ text: String, source: String, to destination: ReplyDestination, replyID: String) -> (Envelope, ConnectionID)? {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, let connection = sessions[destination.sessionID]?.connection else { return nil }
        var inReplyTo: String?
        if let messageID = destination.messageID, let i = messages.lastIndex(where: { $0.id == messageID }) {
            inReplyTo = messages[i].remoteID
            messages[i].resolved = true
            messages[i].played = true
            messages[i].reply = text
        }
        return (Envelope.reply(id: replyID, inReplyTo: inReplyTo, text: text, source: source), connection)
    }

    public mutating func handle(_ event: BridgeEvent, now: Date = Date()) -> [InboxEffect] {
        switch event {
        case .connected:
            return []
        case .disconnected(let connection):
            guard let sessionID = connections.removeValue(forKey: connection) else { return [] }
            end(session: sessionID, on: connection)
            pruneSessions()
            return []
        case .received(let connection, let envelope):
            return receive(envelope, on: connection, now: now)
        }
    }

    private mutating func receive(_ envelope: Envelope, on connection: ConnectionID, now: Date) -> [InboxEffect] {
        typealias T = DanProtocol.MessageType
        switch envelope.type {
        case T.hello:
            let info = envelope.session ?? SessionInfo(id: "connection-\(connection)")
            if let previous = connections[connection], previous != info.id {
                // The connection introduced itself again as another session:
                // the first one must not stay "connected" forever.
                end(session: previous, on: connection)
                pruneSessions()
            }
            connections[connection] = info.id
            var session = sessions[info.id] ?? SessionState(info: info, connection: connection, state: "idle", connectedAt: now, lastActivity: now)
            session.info = info
            session.connection = connection
            if session.state == "ended" { session.state = "idle" }
            session.lastActivity = now
            sessions[info.id] = session
            return [.send(.welcome(app: appIdentifier), connection)]

        case T.message:
            let sessionID = ensureSession(for: connection, now: now)
            let text = (envelope.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !text.isEmpty else { return [] }
            let remoteID = envelope.id ?? "auto-\(now.timeIntervalSince1970)"
            let id = InboxMessage.makeID(session: sessionID, remote: remoteID)
            if messages.contains(where: { $0.id == id }) {
                return []  // re-sent after a reconnect; already shown
            }
            let expectsReply = envelope.expectsReply ?? false
            if expectsReply {
                // The CLI waits for one answer at a time: a new question
                // replaces older open ones from the same session.
                for i in messages.indices where messages[i].sessionID == sessionID && messages[i].awaitsReply {
                    messages[i].resolved = true
                }
            }
            let message = InboxMessage(
                id: id, remoteID: remoteID, sessionID: sessionID,
                kind: MessageKind(wire: envelope.kind), title: envelope.title, text: text,
                detail: envelope.detail.flatMap { $0.isEmpty ? nil : $0 },
                expectsReply: expectsReply, receivedAt: now, resolved: !expectsReply)
            messages.append(message)
            if messages.count > messageLimit {
                messages.removeFirst(messages.count - messageLimit)
            }
            sessions[sessionID]?.lastActivity = now
            return [.announce(message)]

        case T.status:
            let sessionID = ensureSession(for: connection, now: now)
            if let state = envelope.state, !state.isEmpty {
                sessions[sessionID]?.state = state
            }
            sessions[sessionID]?.note = envelope.note.flatMap { $0.isEmpty ? nil : $0 }
            sessions[sessionID]?.lastActivity = now
            return []

        case T.resolved:
            let sessionID = ensureSession(for: connection, now: now)
            guard let remoteID = envelope.id else { return [] }
            let id = InboxMessage.makeID(session: sessionID, remote: remoteID)
            guard let i = messages.lastIndex(where: { $0.id == id }) else { return [] }
            messages[i].resolved = true
            return [.dismiss(id)]

        case T.ping:
            return [.send(.pong, connection)]

        case T.bye:
            if let sessionID = connections[connection] {
                sessions[sessionID]?.state = "ended"
            }
            return []

        default:
            return []
        }
    }

    /// The session for a connection, creating a placeholder if the client
    /// skipped its hello.
    private mutating func ensureSession(for connection: ConnectionID, now: Date) -> String {
        if let id = connections[connection] { return id }
        let id = "connection-\(connection)"
        connections[connection] = id
        sessions[id] = SessionState(info: SessionInfo(id: id), connection: connection, state: "idle", connectedAt: now, lastActivity: now)
        return id
    }

    /// Marks a session as ended, unless it has moved to a newer connection.
    private mutating func end(session sessionID: String, on connection: ConnectionID) {
        guard sessions[sessionID]?.connection == connection else { return }
        sessions[sessionID]?.connection = nil
        sessions[sessionID]?.state = "ended"
        sessions[sessionID]?.note = nil
    }

    /// Forgets ended sessions that have no messages left.
    private mutating func pruneSessions() {
        let referenced = Set(messages.map(\.sessionID))
        for (id, session) in sessions where !session.isConnected && !referenced.contains(id) {
            sessions[id] = nil
        }
    }
}
