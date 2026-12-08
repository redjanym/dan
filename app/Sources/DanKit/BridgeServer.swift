import Foundation
#if canImport(Darwin)
import Darwin
#elseif canImport(Glibc)
import Glibc
#endif

public typealias ConnectionID = Int

/// Something that happened on the socket.
public enum BridgeEvent: Sendable {
    case connected(ConnectionID)
    case received(ConnectionID, Envelope)
    case disconnected(ConnectionID)
}

public enum BridgeError: Error, Equatable, CustomStringConvertible {
    /// Another process is already listening on the socket (Dan is running).
    case alreadyRunning(String)
    case pathTooLong(String)
    case system(String, Int32)

    public var description: String {
        switch self {
        case .alreadyRunning(let path):
            return "Another copy of Dan is already listening on \(path)."
        case .pathTooLong(let path):
            return "The socket path is too long: \(path)"
        case .system(let call, let code):
            return "\(call) failed: \(String(cString: strerror(code)))"
        }
    }
}

/// A small Unix domain socket server speaking newline-delimited JSON.
///
/// It uses plain POSIX sockets and one thread per connection, which is ample
/// for a handful of local CLI sessions and keeps the code portable (the tests
/// run on Linux). Socket file permissions (0600, in a 0700 directory) restrict
/// access to the current user.
public final class BridgeServer: @unchecked Sendable {
    public let path: String
    public let events: AsyncStream<BridgeEvent>

    private let continuation: AsyncStream<BridgeEvent>.Continuation
    private let lock = NSLock()
    private var listenFD: Int32 = -1
    private var running = false
    private var clients: [ConnectionID: Int32] = [:]
    private var nextID: ConnectionID = 1

    public init(path: String) {
        self.path = path
        var cont: AsyncStream<BridgeEvent>.Continuation!
        self.events = AsyncStream(bufferingPolicy: .unbounded) { cont = $0 }
        self.continuation = cont
    }

    deinit {
        stop()
    }

    public var isRunning: Bool {
        locked { running }
    }

    /// Number of open connections.
    public var connectionCount: Int {
        locked { clients.count }
    }

    /// Binds the socket and starts accepting connections.
    public func start() throws {
        guard !isRunning else { return }
        signal(SIGPIPE, SIG_IGN)

        let directory = (path as NSString).deletingLastPathComponent
        try FileManager.default.createDirectory(
            atPath: directory, withIntermediateDirectories: true,
            attributes: [.posixPermissions: 0o700])

        if FileManager.default.fileExists(atPath: path) {
            if BridgeServer.canConnect(to: path) {
                throw BridgeError.alreadyRunning(path)
            }
            unlink(path)  // stale socket from a previous run
        }

        var address = try BridgeServer.address(for: path)
        let fd = socket(AF_UNIX, socketStreamType, 0)
        guard fd >= 0 else { throw BridgeError.system("socket", errno) }

        let bound = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard bound == 0 else {
            let code = errno
            closeDescriptor(fd)
            throw BridgeError.system("bind", code)
        }
        chmod(path, 0o600)
        guard listen(fd, 16) == 0 else {
            let code = errno
            closeDescriptor(fd)
            unlink(path)
            throw BridgeError.system("listen", code)
        }

        locked {
            listenFD = fd
            running = true
        }
        let thread = Thread { [weak self] in self?.acceptLoop(fd) }
        thread.name = "dan.bridge.accept"
        thread.start()
    }

    /// Stops listening, closes every connection and removes the socket file.
    public func stop() {
        let (wasRunning, fds): (Bool, [Int32]) = locked {
            let state = (running, Array(clients.values))
            running = false
            return state
        }
        guard wasRunning else { return }
        for fd in fds {
            shutdown(fd, Int32(SHUT_RDWR))
        }
        unlink(path)
        // The accept loop notices `running == false` within its poll interval
        // and closes the listening socket itself.
    }

    /// Sends an envelope to one connection. Returns false if it could not be
    /// delivered (the connection is then closed).
    @discardableResult
    public func send(_ envelope: Envelope, to id: ConnectionID) -> Bool {
        guard let data = try? envelope.encodedLine() else { return false }
        // Writes happen under the lock so a descriptor can't be closed (and
        // reused) mid-write. Client sockets have a send timeout, so a stuck
        // peer can't block the app for long.
        let delivered: Bool = locked {
            guard let fd = clients[id] else { return false }
            return data.withUnsafeBytes { raw -> Bool in
                guard let base = raw.baseAddress else { return true }
                var offset = 0
                while offset < raw.count {
                    let written = write(fd, base + offset, raw.count - offset)
                    if written < 0 {
                        if errno == EINTR { continue }
                        return false
                    }
                    offset += written
                }
                return true
            }
        }
        if !delivered {
            disconnect(id)
        }
        return delivered
    }

    /// Closes a connection. Its reader thread then reports `.disconnected`.
    public func disconnect(_ id: ConnectionID) {
        locked {
            if let fd = clients[id] {
                shutdown(fd, Int32(SHUT_RDWR))
            }
        }
    }

    // MARK: - Internals

    private func acceptLoop(_ listener: Int32) {
        while isRunning {
            var descriptor = pollfd(fd: listener, events: Int16(POLLIN), revents: 0)
            let ready = poll(&descriptor, 1, 250)
            if ready < 0 {
                if errno == EINTR { continue }
                break
            }
            if ready == 0 { continue }
            let client = accept(listener, nil, nil)
            if client < 0 { continue }
            configure(client)
            let id: ConnectionID = locked {
                let id = nextID
                nextID += 1
                clients[id] = client
                return id
            }
            continuation.yield(.connected(id))
            let thread = Thread { [weak self] in self?.readLoop(id: id, fd: client) }
            thread.name = "dan.bridge.connection.\(id)"
            thread.start()
        }
        closeDescriptor(listener)
        locked { listenFD = -1 }
    }

    private func readLoop(id: ConnectionID, fd: Int32) {
        var lines = LineBuffer()
        var buffer = [UInt8](repeating: 0, count: 16 * 1024)
        while true {
            let count = buffer.withUnsafeMutableBytes { raw in
                read(fd, raw.baseAddress, raw.count)
            }
            if count < 0 {
                if errno == EINTR { continue }
                break
            }
            if count == 0 { break }
            guard let complete = try? lines.append(Data(buffer[0..<count])) else { break }
            for line in complete {
                if let envelope = try? Envelope.decode(line) {
                    continuation.yield(.received(id, envelope))
                }
            }
        }
        locked {
            clients[id] = nil
            closeDescriptor(fd)
        }
        continuation.yield(.disconnected(id))
    }

    private func configure(_ fd: Int32) {
        var timeout = timeval(tv_sec: 2, tv_usec: 0)
        setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, socklen_t(MemoryLayout<timeval>.size))
        #if canImport(Darwin)
        var on: Int32 = 1
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &on, socklen_t(MemoryLayout<Int32>.size))
        #endif
    }

    private func locked<T>(_ body: () throws -> T) rethrows -> T {
        lock.lock()
        defer { lock.unlock() }
        return try body()
    }

    static func address(for path: String) throws -> sockaddr_un {
        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(path.utf8)
        let capacity = MemoryLayout.size(ofValue: address.sun_path)
        guard bytes.count < capacity else { throw BridgeError.pathTooLong(path) }
        withUnsafeMutableBytes(of: &address.sun_path) { raw in
            raw.copyBytes(from: bytes)
            raw[bytes.count] = 0
        }
        #if canImport(Darwin)
        address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        #endif
        return address
    }

    /// True if something accepts connections at `path`.
    public static func canConnect(to path: String) -> Bool {
        guard var address = try? BridgeServer.address(for: path) else { return false }
        let fd = socket(AF_UNIX, socketStreamType, 0)
        guard fd >= 0 else { return false }
        defer { closeDescriptor(fd) }
        let result = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        return result == 0
    }
}

#if canImport(Glibc)
let socketStreamType = Int32(SOCK_STREAM.rawValue)
#else
let socketStreamType = SOCK_STREAM
#endif

/// `close(2)`, named so it can't be confused with methods called `close`.
func closeDescriptor(_ fd: Int32) {
    _ = close(fd)
}
