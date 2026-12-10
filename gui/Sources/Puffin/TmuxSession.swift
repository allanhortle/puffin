import AppKit
import Combine
import Foundation
import GhosttyTerminal

/// A tmux session drawn by the window itself, with tmux in control mode: a
/// terminal for every pane of the current window, placed where tmux's layout
/// puts it, and the session's windows as tabs.
///
/// tmux still holds everything. A pane's output is fed to its terminal, what
/// the terminal would have written to a process is typed into the pane, and
/// the layout is tmux's, redrawn here whenever it says it changed.
@MainActor
final class TmuxSession: ObservableObject {
    struct Tab: Identifiable, Equatable {
        var id: String  // @3
        var name: String
        var active: Bool
    }

    @Published private(set) var tabs: [Tab] = []
    @Published private(set) var layout = Layout()
    /// The size of a cell, in points, once the terminal has said.
    @Published private(set) var cell: CGSize?

    /// A terminal with nothing in it, under the panes. It is the background
    /// between them, and by its size it says how many cells the window holds.
    let backdrop: TerminalViewState
    var onSession: ((String) -> Void)?
    var onGone: (() -> Void)?

    private let control: TmuxControl
    private let controller: TerminalController
    private let router = OutputRouter()
    private var backdropSession: InMemoryTerminalSession!
    private var panes: [String: Pane] = [:]
    private var grid: (columns: Int, rows: Int)?
    private var sent: (columns: Int, rows: Int)?
    /// Whether one pane of the current window is filling it.
    @Published private(set) var zoomed = false
    /// The pane the keys go to.
    @Published private(set) var activePane: String?
    /// What each pane is running, and where: tmux says when either changes.
    @Published private(set) var titles: [String: (command: String, path: String)] = [:]
    private var reloading = false
    private var reloadAgain = false
    private var seeding: Task<Void, Never>?
    private var measuring: AnyCancellable?
    private var room: CGSize?
    /// The gap between a pane and the one under it, in points.
    static let gap: CGFloat = 9

    final class Pane {
        let id: String
        let state: TerminalViewState
        let session: InMemoryTerminalSession
        var grid: (columns: Int, rows: Int)?
        var focus: AnyCancellable?

        init(id: String, state: TerminalViewState, session: InMemoryTerminalSession) {
            self.id = id
            self.state = state
            self.session = session
        }
    }

    init(tmux: String, session name: String) throws {
        // One terminal configuration for every pane. No padding: a pane is
        // exactly its cells, so that the panes meet where tmux says they do.
        controller = TerminalController(
            configSource: Self.ghosttyConfig().map { .file($0) } ?? .none,
            theme: TerminalTheme(light: .init(), dark: .init()),
            terminalConfiguration: TerminalConfiguration {
                $0.withWindowPaddingX(0)
                $0.withWindowPaddingY(0)
                $0.withCustom("window-padding-balance", "false")
                Self.unbindWindowKeys(&$0)
            }
        )
        backdrop = TerminalViewState(controller: controller)
        control = try TmuxControl(tmux: tmux, session: name, path: Shell.path)
        backdropSession = InMemoryTerminalSession(
            write: { _ in },
            resize: { _ in }
        )
        // The surface's own account of its size: the one that knows the cell.
        measuring = backdrop.$surfaceSize.compactMap { $0 }.removeDuplicates().sink { [weak self] metrics in
            DispatchQueue.main.async { MainActor.assumeIsolated { self?.measured(metrics) } }
        }
        backdrop.configuration = TerminalSurfaceOptions(backend: .inMemory(backdropSession))
        let router = router
        control.onOutput = { pane, bytes in router.take(pane: pane, bytes: bytes) }
        control.onEvent = { [weak self] name, rest in self?.event(name, rest) }
        control.onExit = { [weak self] in self?.onGone?() }
    }

    /// The window's own keys: for its list, a new task, the detailed list.
    /// Ghostty has uses of its own for them, and a terminal with the keys
    /// gets them first.
    static func unbindWindowKeys(_ configuration: inout TerminalConfiguration.Builder) {
        for key in ["k", "n", "l"] {
            configuration.withCustom("keybind", "super+\(key)=unbind")
        }
    }

    static func ghosttyConfig() -> String? {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        return [
            ProcessInfo.processInfo.environment["XDG_CONFIG_HOME"].map { "\($0)/ghostty/config" },
            "\(home)/.config/ghostty/config",
            "\(home)/Library/Application Support/com.mitchellh.ghostty/config",
        ].compactMap { $0 }.first { FileManager.default.fileExists(atPath: $0) }
    }

    func stop() { control.stop() }

    func terminal(for pane: String) -> TerminalViewState? { panes[pane]?.state }

    func switchTo(_ name: String) async -> Bool {
        await control.send("switch-client -t \(TmuxControl.quote("=" + name))").ok
    }

    func select(tab: Tab) {
        control.post("select-window -t \(tab.id)")
    }

    func focus() {
        if let activePane { panes[activePane]?.state.requestFocus() }
    }

    // MARK: What tmux says

    private func event(_ name: String, _ rest: [String]) {
        switch name {
        case "session-changed":
            if rest.count > 1 { onSession?(rest.dropFirst().joined(separator: " ")) }
            reload()
        case "layout-change", "session-window-changed", "window-add", "window-close", "window-renamed",
             "unlinked-window-close", "window-pane-changed":
            reload()
        case "subscription-changed":
            // pane $1 @2 1 %3 : zsh|/where/it/is
            guard let colon = rest.firstIndex(of: ":"), colon > 0, rest[colon - 1].hasPrefix("%") else { break }
            let value = rest[(colon + 1)...].joined(separator: " ").split(separator: "|", maxSplits: 1).map(String.init)
            titles[rest[colon - 1]] = (value.first ?? "", value.count > 1 ? value[1] : "")
        default:
            break
        }
    }

    // MARK: What the window asks of tmux

    func split(_ pane: String, sideBySide: Bool) {
        control.post("split-window \(sideBySide ? "-h" : "-v") -t \(pane) -c '#{pane_current_path}'")
    }

    func zoom(_ pane: String) { control.post("resize-pane -Z -t \(pane)") }

    func close(_ pane: String) { control.post("kill-pane -t \(pane)") }

    /// Closes a window, and everything running in its panes.
    func close(tab: Tab) { control.post("kill-window -t \(tab.id)") }

    func newWindow() { control.post("new-window -c '#{pane_current_path}'") }

    func activate(_ pane: String) {
        panes[pane]?.state.requestFocus()
    }

    /// Moves a divider: the pane before it is given a new width or height,
    /// in cells, and tmux lays the rest out again.
    func resize(_ pane: String, vertical: Bool, to cells: Int) {
        control.post("resize-pane -t \(pane) \(vertical ? "-x" : "-y") \(max(cells, 2))")
    }

    /// The backdrop says how big a cell is. The first time, everything else
    /// can start.
    private func measured(_ viewport: TerminalGridMetrics) {
        guard viewport.cellWidthPixels > 0, viewport.cellHeightPixels > 0 else { return }
        let scale = NSApp.keyWindow?.backingScaleFactor ?? NSScreen.main?.backingScaleFactor ?? 2
        let size = CGSize(width: CGFloat(viewport.cellWidthPixels) / scale, height: CGFloat(viewport.cellHeightPixels) / scale)
        if size != cell { cell = size }
        sendSize()
    }

    /// How much room the panes have, in points.
    func fit(_ size: CGSize) {
        guard size != room else { return }
        room = size
        sendSize()
    }

    /// Tells tmux how many cells the window holds. That depends on the
    /// layout as well as the room: the gap between two panes one over
    /// another is not a row tall.
    private func sendSize() {
        guard let cell, let room, room.width > cell.width * 4, room.height > cell.height * 4 else { return }
        let columns = Int(room.width / cell.width)
        let rows = layout.rows(in: room.height, cell: cell.height, gap: Self.gap)
        guard columns > 1, rows > 1 else { return }
        let first = grid == nil
        grid = (columns, rows)
        guard sent.map({ $0 != (columns, rows) }) ?? true else { return }
        sent = (columns, rows)
        control.post("refresh-client -C \(columns)x\(rows)")
        if first {
            control.post("refresh-client -B 'pane:%*:#{pane_current_command}|#{pane_current_path}'")
            reload()
        }
    }

    /// Asks tmux for the session's windows and the current one's layout, and
    /// makes the window agree. One at a time; a change that arrives while
    /// one runs has it run again.
    private func reload() {
        guard grid != nil else { return }
        if reloading {
            reloadAgain = true
            return
        }
        reloading = true
        Task {
            repeat {
                reloadAgain = false
                await load()
            } while reloadAgain
            reloading = false
        }
    }

    private func load() async {
        // The name is last: it is the only one that may hold a space.
        let listed = await control.send(
            "list-windows -F '#{window_id} #{window_active} #{window_zoomed_flag} #{window_visible_layout} #{window_name}'")
        guard listed.ok else { return }
        var found: [Tab] = []
        var shown: Layout?
        for line in listed.lines {
            let parts = line.split(separator: " ", maxSplits: 4).map(String.init)
            guard parts.count >= 4 else { continue }
            let active = parts[1] == "1"
            found.append(Tab(id: parts[0], name: parts.count > 4 ? parts[4] : "", active: active))
            if active {
                shown = Layout(parts[3])
                if zoomed != (parts[2] == "1") { zoomed = parts[2] == "1" }
            }
        }
        if found != tabs { tabs = found }
        let current = await control.send("display-message -p '#{pane_id}'")
        let active = current.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if let shown { apply(shown) }
        if current.ok, active.hasPrefix("%"), active != activePane {
            activePane = active
            panes[active]?.state.requestFocus()
        }
    }

    private func apply(_ new: Layout) {
        let wanted = Set(new.boxes.map(\.id))
        for id in panes.keys where !wanted.contains(id) {
            router.drop(pane: id)
            panes[id] = nil
        }
        // A new pane is drawn from what tmux holds, and so is one whose size
        // changed: tmux has rewrapped its text, and the terminal's own idea
        // of how that goes is not tmux's.
        let before = Dictionary(uniqueKeysWithValues: layout.boxes.map { ($0.id, $0) })
        var fresh: [String] = []
        for box in new.boxes {
            if panes[box.id] == nil {
                panes[box.id] = makePane(box.id)
                fresh.append(box.id)
            } else if let old = before[box.id], old.width != box.width || old.height != box.height {
                fresh.append(box.id)
            }
        }
        if new != layout {
            layout = new
            sendSize()
        }
        // One after another: each is a few questions to tmux and their
        // answers, and the answers come back in the order asked.
        for id in fresh {
            let before = seeding
            seeding = Task { [weak self] in
                await before?.value
                await self?.seed(id)
            }
        }
    }

    private func makePane(_ id: String) -> Pane {
        let control = control
        var made: Pane?
        let session = InMemoryTerminalSession(
            write: { bytes in
                // Keys, pastes and the mouse, as the bytes a process would
                // have read. Sent as bytes, so tmux passes them on untouched.
                var start = bytes.startIndex
                while start < bytes.endIndex {
                    let end = min(start + 256, bytes.endIndex)
                    let hex = bytes[start ..< end].map { String(format: "%02x", $0) }.joined(separator: " ")
                    control.post("send-keys -t \(id) -H \(hex)")
                    start = end
                }
            },
            resize: { [weak self] viewport in
                let size = (Int(viewport.columns), Int(viewport.rows))
                DispatchQueue.main.async { MainActor.assumeIsolated { self?.panes[id]?.grid = size } }
            },
            suppressesPixelOnlyResizes: true
        )
        let state = TerminalViewState(controller: controller)
        state.configuration = TerminalSurfaceOptions(backend: .inMemory(session))
        let pane = Pane(id: id, state: state, session: session)
        made = pane
        _ = made
        // A click in a pane makes it tmux's active pane too.
        pane.focus = state.$isFocused.removeDuplicates().sink { [weak self] focused in
            guard focused, let self, self.activePane != id else { return }
            self.activePane = id
            control.post("select-pane -t \(id)")
        }
        return pane
    }

    /// Draws a pane from what tmux holds of it: its text, then where its
    /// cursor is and what the program in it had asked of the terminal.
    private func seed(_ id: String) async {
        guard let pane = panes[id] else { return }
        // Not before the terminal is the pane's size: text drawn into one
        // that is still growing ends up scrolled out of sight.
        for _ in 0 ..< 60 {
            guard let box = layout.boxes.first(where: { $0.id == id }) else { return }
            if let grid = pane.grid, grid == (box.width, box.height) { break }
            try? await Task.sleep(for: .milliseconds(25))
        }
        let flags = ["pane_width", "pane_height", "cursor_x", "cursor_y", "alternate_on", "cursor_flag",
                     "keypad_cursor_flag", "keypad_flag", "mouse_standard_flag", "mouse_button_flag",
                     "mouse_any_flag", "mouse_sgr_flag", "insert_flag", "wrap_flag", "history_size"]
        let format = flags.map { "#{\($0)}" }.joined(separator: " ")
        let told = await control.send("display-message -p -t \(id) '\(format)'")
        let values = told.text.split(separator: " ").map { Int($0) ?? 0 }
        guard told.ok, values.count == flags.count else { return }
        let flag = Dictionary(uniqueKeysWithValues: zip(flags, values))
        let alternate = flag["alternate_on"] == 1

        // Everything up to the end of the capture's answer is in the capture.
        // What the pane writes after that is new, and is held until the
        // capture has been drawn.
        let history = alternate ? "" : " -S -"
        let router = router
        let captured = await control.send("capture-pane -p -e\(history) -t \(id)") { _ in router.hold(pane: id) }
        guard captured.ok, panes[id] === pane else {
            router.drop(pane: id)
            return
        }

        let esc = "\u{1b}"
        var replay = "\(esc)c"
        if alternate { replay += "\(esc)[?1049h" }
        // The capture stops at the last line with anything on it. The rows
        // under that are put back, so that the pane's screen is the last of
        // what is drawn and its history is all that scrolls off the top.
        let height = flag["pane_height"] ?? 0
        var lines = captured.lines
        let whole = (alternate ? 0 : flag["history_size"] ?? 0) + height
        if lines.count < whole { lines += Array(repeating: "", count: whole - lines.count) }
        replay += lines.joined(separator: "\(esc)[0m\r\n") + "\(esc)[0m"
        for (name, sequence) in [("keypad_cursor_flag", "[?1h"), ("keypad_flag", "="), ("mouse_standard_flag", "[?1000h"),
                                 ("mouse_button_flag", "[?1002h"), ("mouse_any_flag", "[?1003h"),
                                 ("mouse_sgr_flag", "[?1006h"), ("insert_flag", "[4h")] where flag[name] == 1 {
            replay += esc + sequence
        }
        if flag["wrap_flag"] == 0 { replay += "\(esc)[?7l" }
        replay += "\(esc)[\((flag["cursor_y"] ?? 0) + 1);\((flag["cursor_x"] ?? 0) + 1)H"
        replay += flag["cursor_flag"] == 0 ? "\(esc)[?25l" : "\(esc)[?25h"

        router.open(pane: id, session: pane.session, seed: Data(replay.utf8))
        if id == activePane { pane.state.requestFocus() }
    }

    // MARK: Trying it out

    /// With nobody at the window: twice a second, writes what each pane's
    /// terminal shows to a file in a directory, with the layout beside them,
    /// and pastes into the active pane whatever turns up there in `type.txt`.
    func debug(in directory: String?) {
        guard let directory else { return }
        let dir = URL(fileURLWithPath: directory)
        Task { [weak self] in
            while let self, !Task.isCancelled {
                var summary = "grid \(self.grid.map { "\($0.columns)x\($0.rows)" } ?? "?") cell \(self.cell.map { "\($0.width)x\($0.height)" } ?? "?") active \(self.activePane ?? "?")\n"
                summary += "tabs " + self.tabs.map { "\($0.id)\($0.active ? "*" : "") \($0.name)" }.joined(separator: ", ") + "\n"
                for box in self.layout.boxes {
                    let pane = self.panes[box.id]
                    summary += "\(box.id) at \(box.x),\(box.y) \(box.width)x\(box.height) terminal \(pane?.grid.map { "\($0.columns)x\($0.rows)" } ?? "?") title \(self.titles[box.id].map { "\($0.command) in \($0.path)" } ?? "?")\n"
                    try? (pane?.session.readViewportText() ?? "(no surface)")
                        .write(to: dir.appendingPathComponent("pane-\(box.id.dropFirst()).txt"), atomically: true, encoding: .utf8)
                }
                summary += "dividers " + self.layout.dividers.map(\.id).joined(separator: " ") + "\n"
                try? summary.write(to: dir.appendingPathComponent("state.txt"), atomically: true, encoding: .utf8)
                let types = dir.appendingPathComponent("type.txt")
                if let text = try? String(contentsOf: types, encoding: .utf8), let active = self.activePane {
                    try? FileManager.default.removeItem(at: types)
                    _ = self.panes[active]?.state.paste(text: text)
                }
                try? await Task.sleep(for: .milliseconds(500))
            }
        }
    }
}

/// Where each pane's output goes, shared between the main thread and the one
/// reading tmux: to its terminal, into a queue while the terminal is being
/// drawn from a capture, or nowhere.
final class OutputRouter: @unchecked Sendable {
    private enum Route {
        case holding([Data])
        case live(InMemoryTerminalSession)
    }

    private let lock = NSLock()
    private var routes: [String: Route] = [:]

    func take(pane: String, bytes: Data) {
        lock.lock()
        defer { lock.unlock() }
        switch routes[pane] {
        case let .live(session):
            // As a replay, always: tmux has already answered whatever the
            // program asked of its terminal, and a second answer from this
            // one would arrive in the pane as typing.
            session.receiveReplay(bytes)
        case let .holding(held):
            routes[pane] = .holding(held + [bytes])
        case nil:
            break
        }
    }

    func hold(pane: String) {
        lock.lock()
        routes[pane] = .holding([])
        lock.unlock()
    }

    /// The capture, then what was held while it was taken, then live.
    func open(pane: String, session: InMemoryTerminalSession, seed: Data) {
        lock.lock()
        defer { lock.unlock() }
        session.receiveReplay(seed)
        if case let .holding(held) = routes[pane] {
            for bytes in held { session.receiveReplay(bytes) }
        }
        routes[pane] = .live(session)
    }

    func drop(pane: String) {
        lock.lock()
        routes[pane] = nil
        lock.unlock()
    }
}
