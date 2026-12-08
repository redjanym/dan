import Foundation

/// Splits a byte stream into newline-terminated lines.
public struct LineBuffer: Sendable {
    public enum Failure: Error, Equatable {
        case lineTooLong
    }

    public let maxLineBytes: Int
    private var pending = Data()

    public init(maxLineBytes: Int = DanProtocol.maxLineBytes) {
        self.maxLineBytes = maxLineBytes
    }

    /// Appends bytes and returns every complete, non-empty line (without the
    /// line terminator). Throws if a line grows beyond `maxLineBytes`.
    public mutating func append(_ data: Data) throws -> [Data] {
        pending.append(data)
        var lines: [Data] = []
        while let newline = pending.firstIndex(of: 0x0A) {
            var line = Data(pending[pending.startIndex..<newline])
            pending = Data(pending[pending.index(after: newline)...])
            if line.last == 0x0D {
                line.removeLast()
            }
            if !line.isEmpty {
                lines.append(line)
            }
        }
        if pending.count > maxLineBytes {
            pending.removeAll()
            throw Failure.lineTooLong
        }
        return lines
    }
}
