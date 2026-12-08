import Foundation

/// Wire protocol shared with the `dan` CLI (see docs/PROTOCOL.md).
///
/// Transport: a Unix domain socket carrying newline-delimited JSON objects
/// ("envelopes"). The app listens; every CLI session is one connection.
public enum DanProtocol {
    public static let version = 1
    public static let maxLineBytes = 1 << 20

    public enum MessageType {
        public static let hello = "hello"
        public static let welcome = "welcome"
        public static let message = "message"
        public static let status = "status"
        public static let resolved = "resolved"
        public static let reply = "reply"
        public static let ping = "ping"
        public static let pong = "pong"
        public static let bye = "bye"
    }

    public enum Source {
        public static let voice = "voice"
        public static let text = "text"
    }
}

/// What kind of message the agent sent.
public enum MessageKind: String, Codable, Sendable, CaseIterable {
    case question, update, verdict, error

    public init(wire: String?) {
        self = MessageKind(rawValue: wire?.lowercased() ?? "") ?? .update
    }
}

/// Describes one CLI session.
public struct SessionInfo: Codable, Equatable, Sendable {
    public var id: String
    public var agent: String?
    public var name: String?
    public var cwd: String?
    public var pid: Int?

    public init(id: String, agent: String? = nil, name: String? = nil, cwd: String? = nil, pid: Int? = nil) {
        self.id = id
        self.agent = agent
        self.name = name
        self.cwd = cwd
        self.pid = pid
    }
}

/// The single message shape used in both directions. Absent fields are
/// omitted on the wire.
public struct Envelope: Codable, Equatable, Sendable {
    public var type: String
    public var v: Int?
    public var id: String?
    public var session: SessionInfo?
    public var client: String?
    public var app: String?
    public var kind: String?
    public var title: String?
    public var text: String?
    public var detail: String?
    public var expectsReply: Bool?
    public var inReplyTo: String?
    public var source: String?
    public var state: String?
    public var note: String?
    public var by: String?

    enum CodingKeys: String, CodingKey {
        case type, v, id, session, client, app, kind, title, text, detail
        case expectsReply = "expects_reply"
        case inReplyTo = "in_reply_to"
        case source, state, note, by
    }

    public init(
        type: String, v: Int? = nil, id: String? = nil, session: SessionInfo? = nil,
        client: String? = nil, app: String? = nil, kind: String? = nil, title: String? = nil,
        text: String? = nil, detail: String? = nil, expectsReply: Bool? = nil,
        inReplyTo: String? = nil, source: String? = nil, state: String? = nil,
        note: String? = nil, by: String? = nil
    ) {
        self.type = type
        self.v = v
        self.id = id
        self.session = session
        self.client = client
        self.app = app
        self.kind = kind
        self.title = title
        self.text = text
        self.detail = detail
        self.expectsReply = expectsReply
        self.inReplyTo = inReplyTo
        self.source = source
        self.state = state
        self.note = note
        self.by = by
    }

    public static func welcome(app: String) -> Envelope {
        Envelope(type: DanProtocol.MessageType.welcome, v: DanProtocol.version, app: app)
    }

    public static func reply(id: String, inReplyTo: String?, text: String, source: String) -> Envelope {
        Envelope(type: DanProtocol.MessageType.reply, id: id, text: text, inReplyTo: inReplyTo, source: source)
    }

    public static let pong = Envelope(type: DanProtocol.MessageType.pong)
    public static let ping = Envelope(type: DanProtocol.MessageType.ping)

    /// Parses one line (with or without its trailing newline).
    public static func decode(_ line: Data) throws -> Envelope {
        try JSONDecoder().decode(Envelope.self, from: line)
    }

    /// Encodes the envelope as a single line of JSON ending in "\n".
    public func encodedLine() throws -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes, .sortedKeys]
        var data = try encoder.encode(self)
        data.append(0x0A)
        return data
    }
}

/// Where the app listens and the CLI connects.
public enum SocketLocation {
    /// `$DAN_SOCKET`, or `~/.dan/dan.sock`.
    public static func defaultPath(environment: [String: String] = ProcessInfo.processInfo.environment) -> String {
        if let path = environment["DAN_SOCKET"], !path.isEmpty {
            return path
        }
        let home = environment["HOME"].flatMap { $0.isEmpty ? nil : $0 } ?? NSHomeDirectory()
        return (home as NSString).appendingPathComponent(".dan/dan.sock")
    }
}
