import Foundation
import GhosttyTerminal
import SwiftUI

/// A row of the one list, as `puffin pick --json` gives it.
struct Row: Decodable, Identifiable, Equatable {
    var kind: String
    var slug: String?
    var name: String
    var title: String?
    var author: String?
    var word: String
    var colour: String
    var threads: Int?
    var more: Int?
    var agent: String?
    var repo: String?
    var number: Int?
    /// Only in the detailed list: how long it has been as it is, and who it
    /// is with.
    var age: String?
    var with: String?

    var id: String { kind == "task" ? "task \(slug ?? name)" : "review \(repo ?? "")#\(number ?? 0)" }
    var pullRequest: URL? {
        guard let repo, let number, number != 0 else { return nil }
        return URL(string: "https://app.graphite.com/github/pr/\(repo)/\(number)")
    }

    /// Its counts in one short run: •4 is four unresolved threads, ≡6 a
    /// stack of six pull requests.
    var numbers: String {
        var out = ""
        if let threads, threads > 0 { out += "•\(threads)" }
        if let more, more > 0 { out += "≡\(more + 1)" }
        return out
    }

    /// Somebody else's pull request: the only kind there is to approve.
    var approvable: Bool { pullRequest != nil && !(author ?? "").isEmpty }
}

/// What is open over the window, one at a time.
enum Panel {
    case pick, new, approve, list
}

/// Whose rows the detailed list shows.
enum Who: String, CaseIterable, Identifiable {
    case all = "All", mine = "Mine", others = "Others"
    var id: String { rawValue }
    var flag: String? {
        switch self {
        case .all: nil
        case .mine: "--mine"
        case .others: "--others"
        }
    }
}

/// How far back the detailed list goes. Now is what is open; anything else
/// is what has had something happen to it since, finished tasks too.
enum Since: String, CaseIterable, Identifiable {
    case now = "Open now", today = "Today", yesterday = "Yesterday", three = "3 days", week = "7 days", month = "30 days"
    var id: String { rawValue }
    var flag: String? {
        switch self {
        case .now: nil
        case .today: "today"
        case .yesterday: "yesterday"
        case .three: "3d"
        case .week: "7d"
        case .month: "30d"
        }
    }
}

/// The window's state: the list, and the one tmux client the terminal is.
///
/// tmux stays the engine. The terminal runs an ordinary `tmux attach`, and a
/// click in the list moves that client with `switch-client`, so a session,
/// its panes and its agent are exactly what they are in any other terminal.
@MainActor
final class Model: ObservableObject {
    @Published var rows: [Row] = []
    @Published var current: String?  // the session the terminal is showing
    @Published var terminal: TerminalViewState?
    @Published var busy: String?
    @Published var problem: String?
    /// Something that went well, said for a few seconds.
    @Published private(set) var notice: String?
    @Published private(set) var panel: Panel?
    /// Whether the list is open, to choose from.
    var picking: Bool { panel == .pick }

    /// The row the window is on.
    var currentRow: Row? { rows.first { $0.slug != nil && $0.slug == current } }

    func startPicking() { panel = .pick }
    func stopPicking() { dismiss() }

    /// Opens a panel, or puts it away if it is the one that is open.
    func toggle(_ wanted: Panel) {
        if panel == wanted {
            dismiss()
            return
        }
        switch wanted {
        case .new: Task { await loadRepos() }
        case .approve:
            guard let row = currentRow, row.approvable else { return }
            approving = row
        case .list: Task { await loadList() }
        case .pick: break
        }
        panel = wanted
    }

    /// Puts whatever is open away, and the keys back in the terminal.
    func dismiss() {
        panel = nil
        if let session { session.focus() } else { terminal?.requestFocus() }
    }

    // MARK: A new task

    /// The repositories puffin knows, for a new task to be in.
    @Published private(set) var repos: [String] = []

    private func loadRepos() async {
        guard let puffin else { return }
        let listed = await Shell.run(puffin, ["repos"])
        guard listed.ok else { return }
        // A line is a name, then where it is.
        let names = listed.out.split(separator: "\n").compactMap { $0.split(separator: " ").first.map(String.init) }
        if names != repos { repos = names.filter { $0.contains("/") } }
    }

    /// `puffin new`, then to the task it made. No repository leaves it to
    /// puffin's configured default.
    func newTask(prompt: String, repo: String?, bare: Bool) async {
        guard let puffin, busy == nil else { return }
        dismiss()
        problem = nil
        busy = "making the task"
        var args = ["new"]
        if let repo { args += ["-r", repo] }
        if bare { args.append("--bare") }
        let prompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        if !prompt.isEmpty { args += ["--", prompt] }
        // Not from wherever the window was started: with no repository
        // named, puffin would take the one that directory is in.
        let made = await Shell.run(puffin, args, in: "/")
        busy = nil
        guard made.ok else {
            problem = made.err.isEmpty ? "puffin new failed" : made.err
            return
        }
        await refresh()
        // Outside tmux it says "NAME is ready: tmux attach -t NAME".
        let line = made.out.split(separator: "\n").last { $0.contains(" is ready") }
        if let slug = line?.split(separator: " ").first.map(String.init) {
            await show(slug)
        } else {
            problem = "the task was made, but puffin did not say what it is called"
        }
    }

    // MARK: Approving

    /// The pull request the approve panel is about.
    @Published private(set) var approving: Row?

    func startApproving(_ row: Row) {
        guard row.approvable else { return }
        approving = row
        panel = .approve
    }

    func approve(_ row: Row, message: String) async {
        guard let puffin, let repo = row.repo, let number = row.number else { return }
        dismiss()
        problem = nil
        // Nothing waits on it: puffin has the row say reviewed before GitHub
        // has answered, and the window is free to go elsewhere meanwhile.
        say("approving \(repo)#\(number)")
        var args = ["approve", "https://github.com/\(repo)/pull/\(number)"]
        let message = message.trimmingCharacters(in: .whitespacesAndNewlines)
        if !message.isEmpty { args += ["-m", message] }
        let command = args
        async let approving = Shell.run(puffin, command)
        try? await Task.sleep(for: .milliseconds(300))
        await refresh()
        let approved = await approving
        if approved.ok {
            say(approved.out.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: "\n", with: ". "))
        } else {
            problem = approved.err.isEmpty ? "puffin approve failed" : approved.err
        }
        await refresh()
    }

    /// Whether the problem showing is the list's own, which the next good
    /// answer clears.
    private var listFailed = false
    private var saying: Task<Void, Never>?

    private func say(_ text: String) {
        notice = text
        saying?.cancel()
        saying = Task { [weak self] in
            try? await Task.sleep(for: .seconds(6))
            if !Task.isCancelled { self?.notice = nil }
        }
    }

    // MARK: The detailed list

    @Published private(set) var listRows: [Row] = []
    @Published private(set) var listLoading = false
    @Published var listWho = Who.all { didSet { if listWho != oldValue { Task { await loadList() } } } }
    @Published var listSince = Since.now { didSet { if listSince != oldValue { Task { await loadList() } } } }
    /// The status words to show. None is all of them.
    @Published var listStates: Set<String> = []

    /// `puffin list --detail`, as the filters have it.
    /// Quietly is the two seconds' asking again, which says nothing of itself.
    func loadList(quietly: Bool = false) async {
        guard let puffin else { return }
        let who = listWho, since = listSince
        var args = ["list", "--detail", "--json"]
        if let flag = who.flag { args.append(flag) }
        if let flag = since.flag { args += ["--since", flag] }
        if !quietly { listLoading = true }
        let listed = await Shell.run(puffin, args)
        if !quietly { listLoading = false }
        // An answer to a question that has since changed is not wanted.
        guard who == listWho, since == listSince else { return }
        if listed.ok, let decoded = try? JSONDecoder().decode([Row].self, from: Data(listed.out.utf8)) {
            if decoded != listRows { listRows = decoded }
            listStates.formIntersection(decoded.map(\.word))
        } else {
            problem = listed.err.isEmpty ? "puffin list gave nothing to read" : listed.err
        }
    }

    private let puffin = ProcessInfo.processInfo.environment["PUFFIN_BIN"] ?? Shell.find("puffin")
    private let tmux = Shell.find("tmux")
    private let scratch: URL
    private var ttyFile: URL { scratch.appendingPathComponent("client.tty") }
    private var polling: Task<Void, Never>?
    /// `--control` draws a pane itself, with tmux in control mode, in place
    /// of running an ordinary tmux client in the terminal.
    private let controlMode = CommandLine.arguments.contains("--control")
    @Published var session: TmuxSession?

    init() {
        scratch = FileManager.default.temporaryDirectory
            .appendingPathComponent("puffin-gui-\(ProcessInfo.processInfo.processIdentifier)", isDirectory: true)
        try? FileManager.default.createDirectory(at: scratch, withIntermediateDirectories: true)
        // The client says which tty it is on its way into tmux: that is the
        // name `switch-client -c` knows it by.
        let script = """
        #!/bin/sh
        unset TMUX TMUX_PANE
        tty > "$1"
        exec "$2" attach-session -t "=$3"
        """
        try? script.write(to: scratch.appendingPathComponent("attach.sh"), atomically: true, encoding: .utf8)
    }

    func start() {
        guard polling == nil else { return }
        polling = Task { [weak self] in
            // `--open NAME` goes straight to a task.
            let args = CommandLine.arguments
            if let flag = args.firstIndex(of: "--open"), args.indices.contains(flag + 1) {
                await self?.refresh()
                if let row = self?.rows.first(where: { $0.slug == args[flag + 1] }) {
                    await self?.open(row)
                } else if self?.controlMode == true {
                    await self?.show(args[flag + 1])  // any session, for trying it out
                } else {
                    self?.problem = "no task called \(args[flag + 1])"
                }
            }
            // With nothing asked for, the top of the list: the window does
            // not open on nothing. A task, not a review nobody has started,
            // which going to would start.
            if self?.current == nil {
                await self?.refresh()
                if let first = self?.rows.first(where: { $0.kind == "task" }) {
                    await self?.open(first)
                }
            }
            while !Task.isCancelled {
                await self?.refresh()
                try? await Task.sleep(for: .seconds(2))
            }
        }
    }

    func stop() {
        try? FileManager.default.removeItem(at: scratch)
    }

    // MARK: The list

    func refresh() async {
        guard let puffin else {
            problem = "puffin is not on the PATH"
            return
        }
        let listed = await Shell.run(puffin, ["pick", "--json"])
        if listed.ok, let decoded = try? JSONDecoder().decode([Row].self, from: Data(listed.out.utf8)) {
            if decoded != rows { rows = decoded }
            // Only its own complaint: one about something I did stays until
            // I do something else.
            if listFailed {
                listFailed = false
                problem = nil
            }
        } else {
            listFailed = true
            problem = listed.err.isEmpty ? "puffin pick --json gave nothing to read" : listed.err
        }
        if panel == .list { await loadList(quietly: true) }
        // The client can be moved from inside it, by `puffin pick` or a
        // prefix key, and the list should say where it went.
        if terminal != nil, let tmux, let tty = clientTTY() {
            let shown = await Shell.run(tmux, ["display-message", "-p", "-c", tty, "#{session_name}"])
            let name = shown.out.trimmingCharacters(in: .whitespacesAndNewlines)
            if shown.ok, !name.isEmpty, name != current { current = name }
        }
    }

    func refetch() async {
        guard let puffin else { return }
        busy = "asking GitHub"
        _ = await Shell.run(puffin, ["refresh"])
        busy = nil
        await refresh()
    }

    func toggleSnooze(_ row: Row) async {
        guard let puffin else { return }
        _ = await Shell.run(puffin, ["snooze", "--toggle", "--row", row.id])
        await refresh()
    }

    // MARK: Going to a row

    func open(_ row: Row) async {
        guard let puffin, busy == nil else { return }
        problem = nil
        if row.kind == "task", let slug = row.slug {
            busy = "opening \(slug)"
            // Outside tmux this brings the session back if it has gone, and
            // moves nothing.
            let ensured = await Shell.run(puffin, ["switch", slug])
            busy = nil
            guard ensured.ok else {
                problem = ensured.err
                return
            }
            await show(slug)
            return
        }
        guard let repo = row.repo, let number = row.number else { return }
        busy = "checking out \(repo)#\(number)"
        let started = await Shell.run(puffin, ["pr", "\(repo)#\(number)"])
        busy = nil
        guard started.ok else {
            problem = started.err
            return
        }
        await refresh()
        if let slug = rows.first(where: { $0.kind == "task" && $0.repo == repo && $0.number == number })?.slug {
            await show(slug)
        } else {
            problem = "the review of \(repo)#\(number) started, but is not in the list yet"
        }
    }

    private func clientTTY() -> String? {
        guard let text = try? String(contentsOf: ttyFile, encoding: .utf8) else { return nil }
        let tty = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return tty.hasPrefix("/dev/") ? tty : nil
    }

    private func show(_ slug: String) async {
        guard let tmux else {
            problem = "tmux is not on the PATH"
            return
        }
        if controlMode {
            await showControlled(slug, tmux: tmux)
            return
        }
        if let terminal, let tty = clientTTY() {
            let moved = await Shell.run(tmux, ["switch-client", "-c", tty, "-t", "=\(slug)"])
            if moved.ok {
                current = slug
                terminal.requestFocus()
                return
            }
        }
        attach(slug, tmux: tmux)
    }

    private func showControlled(_ slug: String, tmux: String) async {
        if let session, await session.switchTo(slug) {
            current = slug
            session.focus()
            return
        }
        session?.stop()
        do {
            let made = try TmuxSession(tmux: tmux, session: slug)
            made.onSession = { [weak self] name in self?.current = name }
            made.onGone = { [weak self, weak made] in
                guard let self, self.session === made else { return }
                self.session = nil
                self.current = nil
            }
            session = made
            current = slug
            made.debug(in: ProcessInfo.processInfo.environment["PUFFIN_DEBUG_DIR"])
        } catch {
            problem = error.localizedDescription
        }
    }

    /// A new terminal, attached to a session. Only the first click, or one
    /// after the client has gone, gets here.
    private func attach(_ slug: String, tmux: String) {
        try? FileManager.default.removeItem(at: ttyFile)
        let state = Self.makeTerminal()
        let quote = { (s: String) in "'" + s.replacingOccurrences(of: "'", with: "'\\''") + "'" }
        let command = ["/bin/sh", scratch.appendingPathComponent("attach.sh").path, ttyFile.path, tmux, slug]
            .map(quote).joined(separator: " ")
        state.configuration = TerminalSurfaceOptions(command: command)
        state.onClose = { [weak self, weak state] _ in
            // Detached, or its last session closed.
            guard let self, self.terminal === state else { return }
            self.terminal = nil
            self.current = nil
        }
        terminal = state
        current = slug
        state.requestFocus()
    }

    /// Ghostty's own config, when there is one, so the terminal looks as the
    /// rest of this machine's terminals do.
    private static func makeTerminal() -> TerminalViewState {
        if let config = TmuxSession.ghosttyConfig() {
            // An empty theme: the package's default would paint over the file's colours.
            return TerminalViewState(configSource: .file(config), theme: TerminalTheme(light: .init(), dark: .init()),
                                     terminalConfiguration: TerminalConfiguration { TmuxSession.unbindWindowKeys(&$0) })
        }
        return TerminalViewState()
    }
}
