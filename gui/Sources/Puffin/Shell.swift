import Foundation

/// Running the two programs the window is a face for: puffin and tmux.
enum Shell {
    /// The PATH a login shell has. An app opened from the Finder is given
    /// almost none, and puffin and tmux live where the shell's profile says.
    static let path: String = {
        let shell = ProcessInfo.processInfo.environment["SHELL"] ?? "/bin/zsh"
        let found = runSync(shell, ["-lc", "printf %s \"$PATH\""], path: nil).out
        let inherited = ProcessInfo.processInfo.environment["PATH"] ?? ""
        return [found, inherited, "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"]
            .filter { !$0.isEmpty }.joined(separator: ":")
    }()

    static func find(_ name: String) -> String? {
        for dir in path.split(separator: ":") {
            let candidate = "\(dir)/\(name)"
            if FileManager.default.isExecutableFile(atPath: candidate) { return candidate }
        }
        return nil
    }

    struct Result {
        var status: Int32
        var out: String
        var err: String
        var ok: Bool { status == 0 }
    }

    /// `directory` is where it stands, for a command that reads where it is
    /// run from. Otherwise that is wherever the window was started.
    static func run(_ exe: String, _ args: [String], in directory: String? = nil) async -> Result {
        let path = Shell.path
        return await Task.detached { runSync(exe, args, path: path, directory: directory) }.value
    }

    private static func runSync(_ exe: String, _ args: [String], path: String?, directory: String? = nil) -> Result {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: exe)
        process.arguments = args
        if let directory { process.currentDirectoryURL = URL(fileURLWithPath: directory, isDirectory: true) }
        var env = ProcessInfo.processInfo.environment
        // Started from inside tmux, the window is still not in it: puffin
        // would otherwise move whichever terminal it was started from.
        env["TMUX"] = nil
        env["TMUX_PANE"] = nil
        // What comes back is read, not shown: no colours in it.
        env["NO_COLOR"] = "1"
        env["CLICOLOR_FORCE"] = nil
        if let path { env["PATH"] = path }
        process.environment = env
        let out = Pipe(), err = Pipe()
        process.standardOutput = out
        process.standardError = err
        process.standardInput = FileHandle.nullDevice
        do { try process.run() } catch {
            return Result(status: -1, out: "", err: error.localizedDescription)
        }
        // Both pipes are read to the end while it runs, so that neither fills.
        var errData = Data()
        let reading = DispatchGroup()
        reading.enter()
        DispatchQueue.global().async {
            errData = err.fileHandleForReading.readDataToEndOfFile()
            reading.leave()
        }
        let outData = out.fileHandleForReading.readDataToEndOfFile()
        reading.wait()
        process.waitUntilExit()
        return Result(status: process.terminationStatus,
                      out: String(decoding: outData, as: UTF8.self),
                      err: String(decoding: errData, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines))
    }
}
