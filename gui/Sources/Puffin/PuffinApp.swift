import AppKit
import GhosttyTerminal
import SwiftUI

@main
struct PuffinApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @StateObject private var model = Model()

    var body: some Scene {
        Window("Puffin", id: "main") {
            ContentView(model: model)
                .frame(minWidth: 900, minHeight: 500)
                .preferredColorScheme(.dark)
                .onAppear { model.start() }
                .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
                    model.stop()
                }
        }
        .defaultSize(width: 1400, height: 900)
        // No title bar of the system's: the window draws its own along the
        // top, with the task it is on in the middle.
        .windowStyle(.hiddenTitleBar)
        .commands {
            CommandGroup(after: .toolbar) {
                Button("Go to a Task") { model.picking ? model.stopPicking() : model.startPicking() }
                    .keyboardShortcut("k", modifiers: .command)
                Button("New Task") { model.toggle(.new) }
                    .keyboardShortcut("n", modifiers: .command)
                Button("List in Detail") { model.toggle(.list) }
                    .keyboardShortcut("l", modifiers: .command)
                Button("Approve Pull Request") { model.toggle(.approve) }
                    .keyboardShortcut("a", modifiers: [.command, .shift])
                    .disabled(model.currentRow?.approvable != true)
                Button("Refetch from GitHub") { Task { await model.refetch() } }
                    .keyboardShortcut("r", modifiers: [.command, .shift])
            }
        }
    }
}

/// Run from `swift run` there is no bundle to say this is an app with a
/// window and a menu, so it says so itself.
final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationDidFinishLaunching(_: Notification) {
        NSApp.setActivationPolicy(.regular)
        NSApp.activate(ignoringOtherApps: true)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_: NSApplication) -> Bool { true }
}

struct ContentView: View {
    @ObservedObject var model: Model

    var body: some View {
        ZStack(alignment: .top) {
            VStack(spacing: 0) {
                TopBar(model: model)
                content
            }
            if let panel = model.panel, panel != .list {
                // A click anywhere else puts it away.
                Color.black.opacity(0.25)
                    .contentShape(Rectangle())
                    .onTapGesture { model.dismiss() }
                switch panel {
                case .pick:
                    // Over the bar it opened from, from the bar's own top
                    // edge: the bar grown, not something hung under it.
                    Picker(model: model)
                        .padding(.top, (TopBar.height - PickerButton.height) / 2)
                case .new:
                    NewTaskCard(model: model).padding(.top, TopBar.height + 8)
                case .approve:
                    if let row = model.approving {
                        ApproveCard(model: model, row: row).padding(.top, TopBar.height + 8)
                    }
                case .list:
                    EmptyView()
                }
            }
        }
        .ignoresSafeArea(.container, edges: .top)
        .background(Color(nsColor: .windowBackgroundColor))
    }

    private var content: some View {
        ZStack(alignment: .top) {
            Group {
                if let session = model.session {
                    SessionView(session: session)
                        .id(ObjectIdentifier(session))
                } else if let terminal = model.terminal {
                    TerminalSurfaceView(context: terminal)
                        .id(ObjectIdentifier(terminal))
                } else {
                    Text(model.rows.isEmpty ? "Nothing open. Start with: puffin new" : "Choose a task with ⌘K")
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
        }
        .overlay {
            // Over the terminal, in its place: the same window, looked at
            // another way.
            if model.panel == .list { ListPanel(model: model) }
        }
        .overlay(alignment: .bottomLeading) {
            if let said = model.problem ?? model.notice {
                Text(said)
                    .font(.caption)
                    .foregroundStyle(model.problem == nil ? Color.secondary : Color.red)
                    .padding(8)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 6))
                    .padding(8)
            }
        }
    }
}

/// The window's own title bar: the task it is on in the middle, which opens
/// the list, and room at the near end for the window's three buttons.
struct TopBar: View {
    @ObservedObject var model: Model
    static let height: CGFloat = 34

    var body: some View {
        ZStack {
            // A button either side of the bar, so that it stays in the middle.
            HStack(spacing: 6) {
                BarButton(symbol: "list.bullet", says: "List in detail (⌘L)", on: model.panel == .list) { model.toggle(.list) }
                PickerButton(model: model)
                BarButton(symbol: "arrow.clockwise", says: "Refetch from GitHub (⇧⌘R)") { Task { await model.refetch() } }
            }
            HStack {
                BarButton(symbol: "plus", says: "New task (⌘N)", on: model.panel == .new) { model.toggle(.new) }
                Spacer()
                BarButton(symbol: "checkmark.seal", says: approveSays, on: model.panel == .approve) { model.toggle(.approve) }
                    .disabled(model.currentRow?.approvable != true)
            }
            // Past the window's three buttons.
            .padding(.leading, 78)
            .padding(.trailing, 8)
        }
        .frame(height: Self.height)
        .frame(maxWidth: .infinity)
        .overlay(alignment: .bottom) { Rectangle().fill(Color.white.opacity(0.09)).frame(height: 1) }
    }
}

extension TopBar {
    fileprivate var approveSays: String {
        if let row = model.currentRow, row.approvable, let number = row.number {
            return "Approve #\(number) (⇧⌘A)"
        }
        return "Approve: this task is not somebody else's pull request"
    }
}

/// One of the buttons at the far end of the window's top.
struct BarButton: View {
    let symbol: String
    let says: String
    var on = false
    let action: () -> Void
    @Environment(\.isEnabled) private var enabled

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol).font(.system(size: 11, weight: .medium))
                .foregroundStyle(on ? Color.primary : Color.secondary)
                .opacity(enabled ? 1 : 0.35)
                .frame(width: 26, height: 22)
                .background(Color.white.opacity(on ? 0.10 : 0), in: RoundedRectangle(cornerRadius: 5))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(says)
        .accessibilityLabel(says)
    }
}

/// The bar in the middle of the window's top: the task the window is on, and
/// the way to another.
struct PickerButton: View {
    @ObservedObject var model: Model
    static let height: CGFloat = 24
    static let width: CGFloat = 600

    var body: some View {
        Button { model.picking ? model.stopPicking() : model.startPicking() } label: {
            CurrentRow(model: model)
                .background(Color.white.opacity(0.07), in: RoundedRectangle(cornerRadius: 7))
                .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(Color.white.opacity(0.10)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("Go to a task")
        .accessibilityLabel("Go to a task")
        .accessibilityValue(model.current ?? "")
    }
}

/// The task the window is on, as the bar shows it. The list opens with this
/// same row along its top, in the same place, so that it does not move.
struct CurrentRow: View {
    @ObservedObject var model: Model

    var body: some View {
        let row = model.rows.first { $0.slug != nil && $0.slug == model.current }
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass").font(.system(size: 11)).foregroundStyle(.secondary)
            if let busy = model.busy {
                Text(busy).foregroundStyle(.secondary)
            } else if let row {
                Badge(row: row)
                Text(row.name).lineLimit(1).truncationMode(.middle)
            } else {
                Text(model.current ?? "Go to a task").foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            Text("⌘K").font(.caption).foregroundStyle(.tertiary)
        }
        .font(.system(size: 12))
        .padding(.horizontal, 10)
        .frame(width: PickerButton.width, height: PickerButton.height)
    }
}

/// The one list, to type into: every open task and every review asked of me,
/// narrowed as I type to the ones the letters are found in, in order.
struct Picker: View {
    @ObservedObject var model: Model
    @State private var query = ""
    @State private var chosen = 0
    @FocusState private var typing: Bool
    private static let rowHeight: CGFloat = 26

    /// Every row but the one the window is on, which is along the top.
    private var others: [Row] { model.rows.filter { $0.slug == nil || $0.slug != model.current } }
    private var found: [Row] { Fuzzy.filter(others, by: query) }

    var body: some View {
        let rows = found
        VStack(spacing: 0) {
            // Where the bar is, and what the bar shows: a click on it is a
            // click on the bar, and puts the list away.
            CurrentRow(model: model)
                .contentShape(Rectangle())
                .onTapGesture { model.stopPicking() }
            Rectangle().fill(Color.white.opacity(0.09)).frame(height: 1)
            ScrollViewReader { scroll in
                ScrollView {
                    VStack(spacing: 0) {
                        ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
                            RowView(row: row)
                                .padding(.horizontal, 10)
                                .frame(height: Self.rowHeight)
                                .background(index == chosen ? Color.accentColor.opacity(0.30) : .clear, in: RoundedRectangle(cornerRadius: 5))
                                .contentShape(Rectangle())
                                .onTapGesture {
                                    chosen = index
                                    go(rows)
                                }
                                .contextMenu {
                                    RowMenu(model: model, row: row)
                                }
                                .id(row.id)
                        }
                        if rows.isEmpty {
                            Text(model.rows.isEmpty ? "Nothing open" : "Nothing matches")
                                .foregroundStyle(.secondary)
                                .frame(height: 40)
                        }
                    }
                    .padding(6)
                }
                // As tall as the whole list wants, however few rows the
                // letters leave: what is typed into stays where it is.
                .frame(height: min(CGFloat(max(others.count, 1)) * Self.rowHeight + 12, 420))
                .onChange(of: chosen) { _, index in
                    if rows.indices.contains(index) { scroll.scrollTo(rows[index].id) }
                }
            }
            Rectangle().fill(Color.white.opacity(0.09)).frame(height: 1)
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField("Go to a task", text: $query)
                    .textFieldStyle(.plain)
                    .font(.system(size: 14))
                    .focused($typing)
                    .onSubmit { go(rows) }
                    .onKeyPress(.downArrow) { move(1, in: rows) }
                    .onKeyPress(.upArrow) { move(-1, in: rows) }
                    .onKeyPress(.escape) {
                        model.stopPicking()
                        return .handled
                    }
            }
            .padding(.horizontal, 12)
            .frame(height: 38)
        }
        .frame(width: PickerButton.width)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 7))
        .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(Color.white.opacity(0.12)))
        .shadow(color: .black.opacity(0.45), radius: 24, y: 10)
        .onAppear {
            typing = true
        }
        .onChange(of: query) { _, _ in chosen = 0 }
    }

    private func move(_ by: Int, in rows: [Row]) -> KeyPress.Result {
        guard !rows.isEmpty else { return .handled }
        chosen = min(max(chosen + by, 0), rows.count - 1)
        return .handled
    }

    private func go(_ rows: [Row]) {
        guard rows.indices.contains(chosen) else { return }
        let row = rows[chosen]
        model.stopPicking()
        Task { await model.open(row) }
    }
}

/// Finding rows by a few of their letters, in order and not side by side.
enum Fuzzy {
    /// The rows the letters are found in, in the order the list had them:
    /// that order is whose move each is, and typing narrows it without
    /// shuffling it. `puffin pick` does the same.
    static func filter(_ rows: [Row], by query: String) -> [Row] {
        let letters = Array(query.lowercased().filter { !$0.isWhitespace })
        guard !letters.isEmpty else { return rows }
        return rows.filter { row in
            var next = 0
            for character in [row.name, row.word, row.author ?? "", row.title ?? ""].joined(separator: " ").lowercased()
                where next < letters.count && character == letters[next] {
                next += 1
            }
            return next == letters.count
        }
    }
}

/// A session drawn by the window: its tmux windows as tabs along the top,
/// and under them every pane of the current one, where tmux's layout puts
/// it. Flat: the terminal's own background throughout and a line between
/// two panes.
struct SessionView: View {
    @ObservedObject var session: TmuxSession
    private static let inset: CGFloat = 4  // between the window's edge and the text

    var body: some View {
        VStack(spacing: 0) {
            tabs
            GeometryReader { room in
                ZStack(alignment: .topLeading) {
                    // Measures a cell, and is never seen.
                    TerminalSurfaceView(context: session.backdrop)
                        .opacity(0)
                        .allowsHitTesting(false)
                    if let cell = session.cell {
                        let placed = session.layout.placed(cell: cell, gap: TmuxSession.gap)
                        ForEach(placed.panes) { pane in
                            if let terminal = session.terminal(for: pane.box.id) {
                                TerminalSurfaceView(context: terminal)
                                    .frame(width: pane.terminal.width, height: pane.terminal.height)
                                    .offset(x: pane.terminal.minX, y: pane.terminal.minY)
                            }
                        }
                        ForEach(placed.edges) { edge in
                            Rectangle()
                                .fill(Self.line)
                                .frame(width: edge.line.width, height: edge.line.height)
                                .offset(x: edge.line.minX, y: edge.line.minY)
                                .allowsHitTesting(false)
                            DividerHandle(session: session, edge: edge, cell: cell)
                        }
                        // Over the terminals, each in the corner of its pane.
                        ForEach(placed.panes) { pane in
                            PaneMenu(session: session, pane: pane.box.id, alone: placed.panes.count == 1)
                                .offset(x: pane.terminal.maxX - PaneMenu.size - 4, y: pane.terminal.minY + 4)
                        }
                    }
                }
                .frame(width: room.size.width, height: room.size.height, alignment: .topLeading)
                .onAppear { session.fit(room.size) }
                .onChange(of: room.size) { _, size in session.fit(size) }
            }
            .padding(.horizontal, Self.inset)
            .padding(.top, Self.inset)
            .clipped()
        }
        .background(Color(session.backdrop.backgroundColor))
    }

    static let line = Color.white.opacity(0.09)

    /// The session's tmux windows, and a button for another.
    private var tabs: some View {
        HStack(spacing: 0) {
            ForEach(session.tabs) { tab in
                Button { session.select(tab: tab) } label: {
                    HStack(spacing: 7) {
                        Image(systemName: "terminal.fill").font(.system(size: 10))
                        Text(tab.name.isEmpty ? tab.id : tab.name).font(.system(size: 12, weight: .medium)).lineLimit(1)
                    }
                    .foregroundStyle(tab.active ? .primary : .secondary)
                    .padding(.horizontal, 12)
                    .frame(maxWidth: 220, maxHeight: .infinity)
                    .fixedSize(horizontal: true, vertical: false)
                    .background(Color.white.opacity(tab.active ? 0.05 : 0))
                    .overlay(alignment: .top) { Rectangle().fill(Color.accentColor.opacity(tab.active ? 1 : 0)).frame(height: 2) }
                    .overlay(alignment: .trailing) { Rectangle().fill(Self.line).frame(width: 1) }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .contextMenu {
                    Button("Close Window", role: .destructive) { session.close(tab: tab) }
                }
            }
            Button { session.newWindow() } label: {
                Image(systemName: "plus").font(.system(size: 11, weight: .medium)).foregroundStyle(.secondary)
                    .frame(width: 30).frame(maxHeight: .infinity).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("New window")
            Spacer(minLength: 0)
        }
        .frame(height: 28)
        .overlay(alignment: .bottom) { Rectangle().fill(Self.line).frame(height: 1) }
    }
}

/// What tmux would have done to a pane from a prefix key, behind three dots
/// in the pane's corner.
struct PaneMenu: View {
    @ObservedObject var session: TmuxSession
    let pane: String
    let alone: Bool
    @State private var hovered = false
    static let size: CGFloat = 20

    var body: some View {
        Menu {
            Button("Split Right") { session.split(pane, sideBySide: true) }
            Button("Split Down") { session.split(pane, sideBySide: false) }
            if session.zoomed {
                Button("Unzoom") { session.zoom(pane) }
            } else if !alone {
                Button("Zoom") { session.zoom(pane) }
            }
            Divider()
            Button("Close Pane", role: .destructive) { session.close(pane) }
        } label: {
            Image(systemName: "ellipsis").font(.system(size: 11, weight: .bold))
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .frame(width: Self.size, height: Self.size)
        .background(Color(session.backdrop.backgroundColor).opacity(0.85), in: RoundedRectangle(cornerRadius: 5))
        .opacity(hovered ? 1 : 0.45)
        .onHover { hovered = $0 }
    }
}

/// The edge between two panes, to drag: the column tmux leaves between panes
/// side by side, or the gap over a pane that is under another.
struct DividerHandle: View {
    @ObservedObject var session: TmuxSession
    let edge: Layout.Placed.Edge
    let cell: CGSize
    /// The pane being resized and the size it started at, while dragging.
    @State private var start: (pane: String, cells: Int)?
    @State private var sent: Int?

    var body: some View {
        let vertical = edge.divider.vertical
        Color.clear
            .frame(width: vertical ? cell.width : edge.line.width, height: vertical ? edge.line.height : TmuxSession.gap)
            .contentShape(Rectangle())
            .offset(x: vertical ? edge.line.minX - cell.width / 2 : edge.line.minX,
                    y: vertical ? edge.line.minY : edge.line.minY - (TmuxSession.gap / 2).rounded(.down))
            .onHover { inside in
                if inside {
                    (vertical ? NSCursor.resizeLeftRight : NSCursor.resizeUpDown).push()
                } else {
                    NSCursor.pop()
                }
            }
            .gesture(DragGesture(minimumDistance: 1, coordinateSpace: .global)
                .onChanged { drag in
                    if start == nil, let box = session.layout.pane(before: edge.divider) {
                        start = (box.id, vertical ? box.width : box.height)
                    }
                    guard let start else { return }
                    let moved = vertical ? drag.translation.width / cell.width : drag.translation.height / cell.height
                    let cells = start.cells + Int(moved.rounded())
                    if cells != sent {
                        sent = cells
                        session.resize(start.pane, vertical: vertical, to: cells)
                    }
                }
                .onEnded { _ in
                    start = nil
                    sent = nil
                })
    }
}

struct RowView: View {
    let row: Row

    var body: some View {
        HStack(spacing: 8) {
            Badge(row: row)
            Text(row.name).lineLimit(1).truncationMode(.middle).layoutPriority(1)
            if let threads = row.threads, threads > 0 {
                Text("\(threads)").font(.caption).foregroundStyle(.red)
            }
            if let more = row.more, more > 0 {
                Text("+\(more)").font(.caption).foregroundStyle(.secondary)
            }
            if let author = row.author, !author.isEmpty {
                Text(author).font(.caption).foregroundStyle(.blue).lineLimit(1)
            }
            if let title = row.title, !title.isEmpty {
                Text(title).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 4)
            agent.frame(width: 16)
        }
        .contentShape(Rectangle())
    }

    /// An agent's state: turning while it works, a question when it is
    /// waiting on me, a tick when it has finished its turn.
    @ViewBuilder private var agent: some View {
        switch row.agent {
        case "working": ProgressView().controlSize(.small).scaleEffect(0.7)
        case "waiting": Image(systemName: "questionmark.circle.fill").foregroundStyle(.red)
        case "done": Image(systemName: "checkmark.circle").foregroundStyle(.secondary)
        default: Color.clear
        }
    }
}

/// A row's status word, on its colour. As wide as the longest word, so that
/// every name starts in one place.
struct Badge: View {
    let row: Row

    var body: some View {
        Text(row.word)
            .font(.caption2.weight(.semibold))
            .lineLimit(1)
            .foregroundStyle(colour)
            .frame(width: 58)
            .padding(.vertical, 2)
            .background(colour.opacity(0.15), in: Capsule())
    }

    private var colour: Color { Color(puffin: row.colour) }
}

extension Color {
    /// A colour as puffin names it.
    init(puffin name: String) {
        switch name {
        case "red": self = .red
        case "blue": self = .blue
        case "yellow": self = .yellow
        case "green": self = .green
        case "magenta": self = .purple
        default: self = .secondary
        }
    }
}

/// What there is to do to a row besides go to it.
struct RowMenu: View {
    @ObservedObject var model: Model
    let row: Row

    var body: some View {
        if let url = row.pullRequest {
            Button("Open Pull Request") { NSWorkspace.shared.open(url) }
        }
        if row.approvable {
            Button("Approve…") { model.startApproving(row) }
        }
        if row.kind == "task" {
            Button(row.word == "snoozed" ? "Wake" : "Snooze") { Task { await model.toggleSnooze(row) } }
        }
    }
}
