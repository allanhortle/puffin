import Foundation

/// One tmux client in control mode: `tmux -C attach`.
///
/// tmux draws nothing for a client like this. Commands go in as lines and
/// each is answered with a block; what happens in the session comes back as
/// lines that start with a percent sign, a pane's output among them.
final class TmuxControl: @unchecked Sendable {
    struct Reply {
        var ok: Bool
        var lines: [String]
        var text: String { lines.joined(separator: "\n") }
    }

    /// Something happened: the name without its percent sign, and the rest.
    /// Called on the main queue.
    var onEvent: (@MainActor (String, [String]) -> Void)?
    /// A pane wrote something. Called on the reader's thread, in order.
    var onOutput: ((_ pane: String, _ bytes: Data) -> Void)?
    /// The client has gone: detached, or its last session closed.
    var onExit: (@MainActor () -> Void)?

    private let process = Process()
    private let input = Pipe()
    private let output = Pipe()
    private let lock = NSLock()
    /// Who is waiting for each command's answer, oldest first.
    private var waiting: [(reader: ((Reply) -> Void)?, done: CheckedContinuation<Reply, Never>?)] = []
    private var closed = false

    init(tmux: String, session: String, path: String) throws {
        process.executableURL = URL(fileURLWithPath: tmux)
        process.arguments = ["-C", "attach-session", "-t", "=\(session)"]
        var env = ProcessInfo.processInfo.environment
        env["TMUX"] = nil
        env["TMUX_PANE"] = nil
        env["PATH"] = path
        process.environment = env
        process.standardInput = input
        process.standardOutput = output
        process.standardError = FileHandle.nullDevice
        try process.run()
        let thread = Thread { [weak self] in self?.read() }
        thread.name = "tmux control"
        thread.start()
    }

    deinit { stop() }

    func stop() {
        lock.lock()
        let wasClosed = closed
        closed = true
        lock.unlock()
        if !wasClosed {
            try? input.fileHandleForWriting.close()
            if process.isRunning { process.terminate() }
        }
    }

    // MARK: Asking

    /// Sends a command and waits for its answer. `onReader` runs on the
    /// reader's thread the moment the answer ends, before any line after it
    /// is read: the place to say what the next output means.
    func send(_ command: String, onReader: ((Reply) -> Void)? = nil) async -> Reply {
        await withCheckedContinuation { done in
            if !write(command, reader: onReader, done: done) {
                done.resume(returning: Reply(ok: false, lines: ["the tmux client has gone"]))
            }
        }
    }

    /// Sends a command whose answer nobody wants.
    func post(_ command: String) {
        _ = write(command, reader: nil, done: nil)
    }

    private func write(_ command: String, reader: ((Reply) -> Void)?, done: CheckedContinuation<Reply, Never>?) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard !closed else { return false }
        // In the queue and down the pipe under one lock: answers come back
        // in the order the commands went.
        waiting.append((reader, done))
        do {
            try input.fileHandleForWriting.write(contentsOf: Data((command + "\n").utf8))
        } catch {
            waiting.removeLast()
            return false
        }
        return true
    }

    static func quote(_ s: String) -> String {
        "'" + s.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    // MARK: Reading

    private func read() {
        let handle = output.fileHandleForReading
        var pending = Data()
        var block: [String]?  // the lines of the answer being read
        var ours = false  // whether that answer is to a command of this client's
        while true {
            let chunk = handle.availableData
            if chunk.isEmpty { break }
            pending.append(chunk)
            while let newline = pending.firstIndex(of: 0x0A) {
                let line = pending[pending.startIndex ..< newline]
                pending = pending[(newline + 1)...]
                handleLine(line, block: &block, ours: &ours)
            }
            // Slices keep the indices of what they were cut from.
            pending = Data(pending)
        }
        finish()
    }

    private func handleLine(_ line: Data, block: inout [String]?, ours: inout Bool) {
        if block != nil {
            let ended = line.starts(with: Data("%end ".utf8))
            if ended || line.starts(with: Data("%error ".utf8)) {
                let reply = Reply(ok: ended, lines: block ?? [])
                block = nil
                if ours { answer(reply) }
                return
            }
            block?.append(String(decoding: line, as: UTF8.self))
            return
        }
        guard line.first == UInt8(ascii: "%") else { return }
        if line.starts(with: Data("%output ".utf8)) {
            let rest = line.dropFirst("%output ".utf8.count)
            guard let space = rest.firstIndex(of: 0x20) else { return }
            let pane = String(decoding: rest[rest.startIndex ..< space], as: UTF8.self)
            onOutput?(pane, Self.unescape(rest[(space + 1)...]))
            return
        }
        let words = String(decoding: line.dropFirst(), as: UTF8.self).split(separator: " ").map(String.init)
        guard let name = words.first else { return }
        if name == "begin" {
            block = []
            // The last number says whose command it answers: the attach
            // that started the client is not one anybody is waiting on.
            ours = words.last == "1"
            return
        }
        let rest = Array(words.dropFirst())
        DispatchQueue.main.async { [weak self] in
            MainActor.assumeIsolated { self?.onEvent?(name, rest) }
        }
    }

    private func answer(_ reply: Reply) {
        lock.lock()
        let next = waiting.isEmpty ? nil : waiting.removeFirst()
        lock.unlock()
        next?.reader?(reply)
        next?.done?.resume(returning: reply)
    }

    private func finish() {
        lock.lock()
        closed = true
        let left = waiting
        waiting = []
        lock.unlock()
        for one in left {
            one.done?.resume(returning: Reply(ok: false, lines: ["the tmux client has gone"]))
        }
        DispatchQueue.main.async { [weak self] in
            MainActor.assumeIsolated { self?.onExit?() }
        }
    }

    /// A pane's output as tmux sends it: anything below a space, and the
    /// backslash, as a backslash and three octal digits.
    static func unescape(_ escaped: Data) -> Data {
        var out = Data(capacity: escaped.count)
        var i = escaped.startIndex
        let end = escaped.endIndex
        while i < end {
            let byte = escaped[i]
            if byte == UInt8(ascii: "\\"), i + 3 < end {
                let digits = escaped[(i + 1) ... (i + 3)]
                if digits.allSatisfy({ $0 >= 0x30 && $0 <= 0x37 }) {
                    out.append(digits.reduce(UInt8(0)) { ($0 << 3) | ($1 - 0x30) })
                    i += 4
                    continue
                }
            }
            out.append(byte)
            i += 1
        }
        return out
    }
}
