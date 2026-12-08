import Foundation
import XCTest
@testable import DanKit
#if canImport(Darwin)
import Darwin
#elseif canImport(Glibc)
import Glibc
#endif

final class ProtocolTests: XCTestCase {
    /// The fixtures are shared with the Go CLI's tests.
    func testSharedFixturesRoundTrip() throws {
        let dir = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("protocol/fixtures")
        let files = try FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)
            .filter { $0.pathExtension == "json" }
        XCTAssertGreaterThan(files.count, 5)
        for file in files {
            let raw = try Data(contentsOf: file)
            let envelope = try Envelope.decode(raw)
            let line = try envelope.encodedLine()
            XCTAssertEqual(line.last, 0x0A, file.lastPathComponent)
            XCTAssertEqual(line.filter { $0 == 0x0A }.count, 1, "one line: \(file.lastPathComponent)")
            let want = try JSONSerialization.jsonObject(with: raw) as! NSDictionary
            let got = try JSONSerialization.jsonObject(with: line) as! NSDictionary
            XCTAssertEqual(want, got, file.lastPathComponent)
        }
    }

    func testDecodeFields() throws {
        let line = #"{"type":"message","id":"m-1","kind":"question","text":"SQLite?","expects_reply":true,"future_field":42}"#
        let e = try Envelope.decode(Data(line.utf8))
        XCTAssertEqual(e.type, "message")
        XCTAssertEqual(e.expectsReply, true)
        XCTAssertEqual(MessageKind(wire: e.kind), .question)
        XCTAssertEqual(MessageKind(wire: "weird"), .update)
        XCTAssertThrowsError(try Envelope.decode(Data(#"{"text":"no type"}"#.utf8)))
    }

    func testEncodingOmitsNilAndKeepsOneLine() throws {
        let line = try Envelope.reply(id: "r-1", inReplyTo: nil, text: "line one\nline two / ok", source: "voice").encodedLine()
        let s = String(decoding: line, as: UTF8.self)
        XCTAssertFalse(s.contains("in_reply_to"))
        XCTAssertTrue(s.contains(#""text":"line one\nline two / ok""#), s)
        XCTAssertEqual(s.filter { $0 == "\n" }.count, 1)
    }

    func testSocketLocation() {
        XCTAssertEqual(SocketLocation.defaultPath(environment: ["DAN_SOCKET": "/tmp/x.sock"]), "/tmp/x.sock")
        XCTAssertEqual(SocketLocation.defaultPath(environment: ["HOME": "/Users/ada"]), "/Users/ada/.dan/dan.sock")
    }
}

final class LineBufferTests: XCTestCase {
    func testSplitsAcrossChunks() throws {
        var buffer = LineBuffer()
        XCTAssertEqual(try buffer.append(Data("{\"a\"".utf8)), [])
        let lines = try buffer.append(Data(":1}\r\n\n{\"b\":2}\n{\"c\"".utf8))
        XCTAssertEqual(lines.map { String(decoding: $0, as: UTF8.self) }, [#"{"a":1}"#, #"{"b":2}"#])
        XCTAssertEqual(try buffer.append(Data(":3}\n".utf8)).count, 1)
    }

    func testRejectsHugeLines() {
        var buffer = LineBuffer(maxLineBytes: 8)
        XCTAssertThrowsError(try buffer.append(Data("0123456789".utf8)))
    }
}

final class InboxTests: XCTestCase {
    let t0 = Date(timeIntervalSince1970: 1_000)

    func hello(_ id: String, name: String = "shop", agent: String = "claude") -> Envelope {
        Envelope(type: "hello", v: 1, session: SessionInfo(id: id, agent: agent, name: name))
    }

    func question(_ id: String, _ text: String) -> Envelope {
        Envelope(type: "message", id: id, kind: "question", text: text, expectsReply: true)
    }

    func testHelloQuestionReply() {
        var inbox = Inbox(appIdentifier: "Dan/test")
        XCTAssertEqual(inbox.handle(.received(1, hello("s1")), now: t0), [.send(.welcome(app: "Dan/test"), 1)])
        XCTAssertEqual(inbox.connectedSessions.map(\.displayName), ["shop"])
        XCTAssertEqual(inbox.connectedSessions.first?.agentLabel, "Claude")

        let effects = inbox.handle(.received(1, question("m-1", "SQLite or Postgres?")), now: t0)
        guard case .announce(let message)? = effects.first else { return XCTFail("expected announce") }
        XCTAssertEqual(message.kind, .question)
        XCTAssertTrue(message.awaitsReply)
        XCTAssertEqual(inbox.awaitingReply.count, 1)
        XCTAssertEqual(inbox.unplayed.count, 1)

        // Re-sent after a reconnect: not announced twice.
        XCTAssertEqual(inbox.handle(.received(1, question("m-1", "SQLite or Postgres?"))), [])

        let destination = inbox.replyDestination()
        XCTAssertEqual(destination, ReplyDestination(sessionID: "s1", messageID: "s1/m-1"))
        let sent = inbox.reply("  SQLite  ", source: "voice", to: destination!, replyID: "r-1")
        XCTAssertEqual(sent?.1, 1)
        XCTAssertEqual(sent?.0, Envelope.reply(id: "r-1", inReplyTo: "m-1", text: "SQLite", source: "voice"))
        XCTAssertEqual(inbox.message(withID: "s1/m-1")?.reply, "SQLite")
        XCTAssertTrue(inbox.awaitingReply.isEmpty)
        XCTAssertTrue(inbox.unplayed.isEmpty)
    }

    func testUpdatesDoNotAwaitReplies() {
        var inbox = Inbox(appIdentifier: "Dan")
        _ = inbox.handle(.received(1, hello("s1")))
        _ = inbox.handle(.received(1, Envelope(type: "message", id: "m-1", kind: "update", text: "Halfway.")))
        XCTAssertTrue(inbox.awaitingReply.isEmpty)
        XCTAssertEqual(inbox.unplayed.count, 0, "updates are informational and start resolved")
        // But you can still talk to the session.
        XCTAssertEqual(inbox.replyDestination(), ReplyDestination(sessionID: "s1", messageID: "s1/m-1"))
    }

    func testNewQuestionSupersedesOlderOne() {
        var inbox = Inbox(appIdentifier: "Dan")
        _ = inbox.handle(.received(1, hello("s1")))
        _ = inbox.handle(.received(1, question("m-1", "First?")))
        _ = inbox.handle(.received(1, question("m-2", "Second?")))
        XCTAssertEqual(inbox.awaitingReply.map(\.remoteID), ["m-2"])
    }

    func testResolvedElsewhereDismisses() {
        var inbox = Inbox(appIdentifier: "Dan")
        _ = inbox.handle(.received(1, hello("s1")))
        _ = inbox.handle(.received(1, question("m-1", "Ship?")))
        XCTAssertEqual(inbox.handle(.received(1, Envelope(type: "resolved", id: "m-1", by: "terminal"))), [.dismiss("s1/m-1")])
        XCTAssertTrue(inbox.awaitingReply.isEmpty)
    }

    func testMultipleSessionsAndPreferredTarget() {
        var inbox = Inbox(appIdentifier: "Dan")
        _ = inbox.handle(.received(1, hello("s1", name: "api")), now: t0)
        _ = inbox.handle(.received(2, hello("s2", name: "web", agent: "codex")), now: t0.addingTimeInterval(1))
        _ = inbox.handle(.received(1, question("m-1", "API question?")), now: t0.addingTimeInterval(2))
        _ = inbox.handle(.received(2, question("m-1", "Web question?")), now: t0.addingTimeInterval(3))
        XCTAssertEqual(inbox.connectedSessions.map(\.displayName), ["api", "web"])
        XCTAssertEqual(inbox.replyDestination()?.sessionID, "s2", "newest open question wins")
        XCTAssertEqual(inbox.replyDestination(preferred: "s1/m-1")?.sessionID, "s1")
        let sent = inbox.reply("yes", source: "text", to: inbox.replyDestination(preferred: "s1/m-1")!, replyID: "r")
        XCTAssertEqual(sent?.1, 1)
    }

    func testDisconnectAndReconnect() {
        var inbox = Inbox(appIdentifier: "Dan")
        _ = inbox.handle(.received(1, hello("s1")))
        _ = inbox.handle(.received(1, question("m-1", "Still there?")))
        _ = inbox.handle(.disconnected(1))
        XCTAssertTrue(inbox.connectedSessions.isEmpty)
        XCTAssertTrue(inbox.awaitingReply.isEmpty, "can't answer a session that is gone")
        XCTAssertNil(inbox.replyDestination())
        XCTAssertNil(inbox.reply("hi", source: "voice", to: ReplyDestination(sessionID: "s1", messageID: nil), replyID: "r"))
        XCTAssertNotNil(inbox.sessions["s1"], "kept while its messages are shown")

        // Same session comes back on a new connection.
        _ = inbox.handle(.received(7, hello("s1")))
        XCTAssertEqual(inbox.awaitingReply.count, 1)
        XCTAssertEqual(inbox.reply("yes", source: "voice", to: inbox.replyDestination()!, replyID: "r")?.1, 7)
    }

    func testSessionsWithoutMessagesArePrunedAndStatusTracked() {
        var inbox = Inbox(appIdentifier: "Dan")
        _ = inbox.handle(.received(1, hello("s1")))
        _ = inbox.handle(.received(1, Envelope(type: "status", state: "working", note: "Bash: npm test")))
        XCTAssertEqual(inbox.sessions["s1"]?.state, "working")
        XCTAssertEqual(inbox.sessions["s1"]?.note, "Bash: npm test")
        XCTAssertEqual(inbox.replyDestination(), ReplyDestination(sessionID: "s1", messageID: nil))
        _ = inbox.handle(.disconnected(1))
        XCTAssertNil(inbox.sessions["s1"])
    }

    func testSecondHelloOnAConnectionEndsTheFirstSession() {
        var inbox = Inbox(appIdentifier: "Dan/test")
        _ = inbox.handle(.received(1, Envelope(type: "hello", session: SessionInfo(id: "a"))))
        _ = inbox.handle(.received(1, Envelope(type: "message", id: "m-1", kind: "update", text: "Hi.")))
        _ = inbox.handle(.received(1, Envelope(type: "hello", session: SessionInfo(id: "b"))))
        XCTAssertEqual(inbox.connectedSessions.map(\.id), ["b"])
        XCTAssertEqual(inbox.sessions["a"]?.state, "ended")
        _ = inbox.handle(.disconnected(1))
        XCTAssertTrue(inbox.connectedSessions.isEmpty)
    }

    func testPingAndMessageLimit() {
        var inbox = Inbox(appIdentifier: "Dan", messageLimit: 3)
        XCTAssertEqual(inbox.handle(.received(1, .ping)), [.send(.pong, 1)])
        for i in 0..<5 {
            _ = inbox.handle(.received(1, Envelope(type: "message", id: "m-\(i)", text: "n\(i)")))
        }
        XCTAssertEqual(inbox.messages.map(\.text), ["n2", "n3", "n4"])
        XCTAssertEqual(inbox.connectedSessions.count, 1, "a client without hello still gets a session")
    }
}

final class BridgeServerTests: XCTestCase {
    var directory: String!

    override func setUpWithError() throws {
        directory = "/tmp/dankit-\(getpid())-\(Int.random(in: 0..<1_000_000))"
        try FileManager.default.createDirectory(atPath: directory, withIntermediateDirectories: true)
    }

    override func tearDown() {
        try? FileManager.default.removeItem(atPath: directory)
    }

    /// A tiny blocking client for tests.
    final class Client {
        let fd: Int32
        var buffer = LineBuffer()
        init(path: String) throws {
            fd = socket(AF_UNIX, socketStreamType, 0)
            var address = try BridgeServer.address(for: path)
            let rc = withUnsafePointer(to: &address) { p in
                p.withMemoryRebound(to: sockaddr.self, capacity: 1) { connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
            }
            guard rc == 0 else { throw BridgeError.system("connect", errno) }
        }
        func send(_ envelope: Envelope) throws {
            let data = try envelope.encodedLine()
            _ = data.withUnsafeBytes { write(fd, $0.baseAddress, $0.count) }
        }
        func receive() throws -> Envelope? {
            var bytes = [UInt8](repeating: 0, count: 4096)
            while true {
                let n = bytes.withUnsafeMutableBytes { read(fd, $0.baseAddress, $0.count) }
                if n <= 0 { return nil }
                if let line = try buffer.append(Data(bytes[0..<n])).first { return try Envelope.decode(line) }
            }
        }
        func close() { closeDescriptor(fd) }
    }

    func next(_ iterator: inout AsyncStream<BridgeEvent>.Iterator) async -> BridgeEvent? {
        await iterator.next()
    }

    func testRoundTrip() async throws {
        let path = directory + "/d.sock"
        let server = BridgeServer(path: path)
        try server.start()
        defer { server.stop() }

        // The socket is private to the user.
        let attributes = try FileManager.default.attributesOfItem(atPath: path)
        XCTAssertEqual((attributes[.posixPermissions] as? NSNumber)?.intValue, 0o600)

        var events = server.events.makeAsyncIterator()
        let client = try Client(path: path)
        guard case .connected(let id)? = await next(&events) else { return XCTFail("no connect") }

        try client.send(Envelope(type: "hello", v: 1, session: SessionInfo(id: "s1", agent: "claude")))
        guard case .received(id, let hello)? = await next(&events) else { return XCTFail("no hello") }
        XCTAssertEqual(hello.session?.id, "s1")

        XCTAssertTrue(server.send(.welcome(app: "Dan/test"), to: id))
        XCTAssertEqual(try client.receive()?.app, "Dan/test")

        client.close()
        guard case .disconnected(id)? = await next(&events) else { return XCTFail("no disconnect") }
        XCTAssertFalse(server.send(.ping, to: id))
        XCTAssertEqual(server.connectionCount, 0)

        // A second server on the same path refuses to start.
        XCTAssertThrowsError(try BridgeServer(path: path).start()) { error in
            XCTAssertEqual(error as? BridgeError, .alreadyRunning(path))
        }
    }

    func testReplacesStaleSocket() throws {
        let path = directory + "/stale.sock"
        try leaveStaleSocket(at: path)
        XCTAssertFalse(BridgeServer.canConnect(to: path))

        let server = BridgeServer(path: path)
        XCTAssertNoThrow(try server.start())
        XCTAssertTrue(BridgeServer.canConnect(to: path))
        server.stop()
        XCTAssertFalse(FileManager.default.fileExists(atPath: path))
    }

    /// The path is configurable, so it may point at something precious.
    func testNeverDeletesAFileThatIsNotASocket() throws {
        let path = directory + "/notes.txt"
        let contents = Data("keep me".utf8)
        XCTAssertTrue(FileManager.default.createFile(atPath: path, contents: contents))
        XCTAssertThrowsError(try BridgeServer(path: path).start()) { error in
            XCTAssertEqual(error as? BridgeError, .notASocket(path))
        }
        XCTAssertEqual(FileManager.default.contents(atPath: path), contents)
    }

    /// Even with a wide-open umask the socket is never created for others.
    func testSocketIsPrivateWhateverTheUmask() throws {
        let path = directory + "/umask.sock"
        let previous = umask(0)
        defer { umask(previous) }
        let server = BridgeServer(path: path)
        try server.start()
        defer { server.stop() }
        let attributes = try FileManager.default.attributesOfItem(atPath: path)
        XCTAssertEqual((attributes[.posixPermissions] as? NSNumber)?.intValue, 0o600)
        XCTAssertEqual(umask(0), 0, "the server must restore the umask")
    }

    func testPeerUserID() throws {
        let path = directory + "/peer.sock"
        let server = BridgeServer(path: path)
        try server.start()
        defer { server.stop() }
        let client = try Client(path: path)
        defer { client.close() }
        XCTAssertEqual(BridgeServer.peerUserID(of: client.fd), geteuid())
        XCTAssertNil(BridgeServer.peerUserID(of: -1))
    }

    func testPathTooLong() {
        let path = directory + "/" + String(repeating: "x", count: 200) + ".sock"
        XCTAssertThrowsError(try BridgeServer(path: path).start()) { error in
            XCTAssertEqual(error as? BridgeError, .pathTooLong(path))
        }
    }
}

/// Leaves a socket file nobody listens on, as a crash does. A free function,
/// because inside an XCTestCase `bind` means Cocoa bindings on macOS.
private func leaveStaleSocket(at path: String) throws {
    let fd = socket(AF_UNIX, socketStreamType, 0)
    defer { closeDescriptor(fd) }
    var address = try BridgeServer.address(for: path)
    let bound = withUnsafePointer(to: &address) { pointer in
        pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) {
            bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
        }
    }
    guard bound == 0 else { throw BridgeError.system("bind", errno) }
}
