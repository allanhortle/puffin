import AppKit
import SwiftUI

/// The look of something open over the window: the picker's.
private struct Card: ViewModifier {
    func body(content: Content) -> some View {
        content
            .frame(width: 520)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 7))
            .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(Color.white.opacity(0.12)))
            .shadow(color: .black.opacity(0.45), radius: 24, y: 10)
    }
}

private let hairline = Color.white.opacity(0.09)

/// `puffin new`: what to tell the agent, and which repository it is in.
struct NewTaskCard: View {
    @ObservedObject var model: Model
    @State private var prompt = ""
    @State private var repo = ""  // none is puffin's configured default
    @State private var bare = false
    @AppStorage("newTaskRepo") private var lastRepo = ""
    @FocusState private var typing: Bool

    var body: some View {
        VStack(spacing: 0) {
            ZStack(alignment: .topLeading) {
                if prompt.isEmpty {
                    Text("What is the task?").foregroundStyle(.tertiary).padding(.leading, 5).allowsHitTesting(false)
                }
                TextEditor(text: $prompt)
                    .scrollContentBackground(.hidden)
                    .focused($typing)
                    .onKeyPress(.escape) {
                        model.dismiss()
                        return .handled
                    }
            }
            .font(.system(size: 14))
            .frame(height: 110)
            .padding(.horizontal, 8)
            .padding(.vertical, 10)
            Rectangle().fill(hairline).frame(height: 1)
            HStack(spacing: 12) {
                SwiftUI.Picker("Repository", selection: $repo) {
                    Text("Default repository").tag("")
                    if !model.repos.isEmpty { Divider() }
                    ForEach(model.repos, id: \.self) { Text($0).tag($0) }
                    // Chosen before the repositories have been listed.
                    if !repo.isEmpty, !model.repos.contains(repo) { Text(repo).tag(repo) }
                }
                .labelsHidden()
                .fixedSize()
                Toggle("No worktree", isOn: $bare)
                    .toggleStyle(.checkbox)
                    .help("An agent that can only read the repository")
                Spacer()
                Button("Make Task") { make() }
                    .keyboardShortcut(.return, modifiers: .command)
                    .help("⌘↩")
            }
            .font(.system(size: 12))
            .padding(.horizontal, 12)
            .frame(height: 42)
        }
        .modifier(Card())
        .onExitCommand { model.dismiss() }
        .onAppear {
            // Where the window is, if that is in a repository, or wherever
            // the last one was made.
            repo = model.currentRow?.repo ?? lastRepo
            typing = true
        }
    }

    private func make() {
        lastRepo = repo
        Task { await model.newTask(prompt: prompt, repo: repo.isEmpty ? nil : repo, bare: bare) }
    }
}

/// `puffin approve`: which pull request, and what to say with it. Nothing is
/// sent until the button.
struct ApproveCard: View {
    @ObservedObject var model: Model
    let row: Row
    @State private var message = ""
    @FocusState private var typing: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text("Approve").fontWeight(.semibold)
                    if let url = row.pullRequest, let repo = row.repo, let number = row.number {
                        Link("\(repo)#\(number)", destination: url)
                    }
                    if let author = row.author { Text("by \(author)").foregroundStyle(.secondary) }
                }
                if let title = row.title, !title.isEmpty {
                    Text(title).foregroundStyle(.secondary).lineLimit(2)
                }
            }
            .font(.system(size: 13))
            .padding(12)
            Rectangle().fill(hairline).frame(height: 1)
            TextField("Say something with it, or nothing", text: $message, axis: .vertical)
                .textFieldStyle(.plain)
                .font(.system(size: 14))
                .lineLimit(1...6)
                .focused($typing)
                .onSubmit { approve() }
                .onKeyPress(.escape) {
                    model.dismiss()
                    return .handled
                }
                .padding(12)
            Rectangle().fill(hairline).frame(height: 1)
            HStack {
                Text("As it stands now. Notes waiting in your pending review go out with it.")
                    .font(.caption).foregroundStyle(.secondary)
                Spacer()
                Button("Cancel") { model.dismiss() }
                Button("Approve") { approve() }
                    .keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, 12)
            .frame(height: 42)
        }
        .modifier(Card())
        .onExitCommand { model.dismiss() }
        .onAppear { typing = true }
    }

    private func approve() {
        Task { await model.approve(row, message: message) }
    }
}

/// `puffin list --detail`, in the terminal's place: every row with its pull
/// request, how long it has been as it is and who it is with, and along the
/// top what to leave out.
struct ListPanel: View {
    @ObservedObject var model: Model
    @State private var query = ""
    @State private var chosen = 0
    @FocusState private var typing: Bool

    /// The status words the rows have, in the order they come, and how many
    /// rows of each.
    private var words: [(word: String, colour: String, count: Int)] {
        var out: [(word: String, colour: String, count: Int)] = []
        for row in model.listRows {
            if let at = out.firstIndex(where: { $0.word == row.word }) {
                out[at].count += 1
            } else {
                out.append((row.word, row.colour, 1))
            }
        }
        return out
    }

    private var shown: [Row] {
        Fuzzy.filter(model.listRows.filter { model.listStates.isEmpty || model.listStates.contains($0.word) }, by: query)
    }

    var body: some View {
        let rows = shown
        VStack(spacing: 0) {
            filters(count: rows.count)
            Rectangle().fill(hairline).frame(height: 1)
            ScrollViewReader { scroll in
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
                            DetailRow(row: row)
                                .padding(.horizontal, 10)
                                .frame(height: 44)
                                .background(index == chosen ? Color.accentColor.opacity(0.22) : .clear, in: RoundedRectangle(cornerRadius: 5))
                                .contentShape(Rectangle())
                                .onTapGesture { go(row) }
                                .contextMenu { RowMenu(model: model, row: row) }
                                .id(row.id)
                        }
                        if rows.isEmpty {
                            Text(model.listLoading ? "Asking puffin" : model.listRows.isEmpty ? "Nothing here" : "Nothing matches")
                                .foregroundStyle(.secondary)
                                .frame(height: 80)
                        }
                    }
                    .padding(8)
                    .frame(maxWidth: 1100)
                    .frame(maxWidth: .infinity)
                }
                .onChange(of: chosen) { _, index in
                    if rows.indices.contains(index) { scroll.scrollTo(rows[index].id) }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(nsColor: .windowBackgroundColor))
        .onAppear { typing = true }
        .onChange(of: query) { _, _ in chosen = 0 }
        .onChange(of: model.listStates) { _, _ in chosen = 0 }
    }

    private func filters(count: Int) -> some View {
        HStack(spacing: 10) {
            SwiftUI.Picker("Whose", selection: $model.listWho) {
                ForEach(Who.allCases) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
            SwiftUI.Picker("Since", selection: $model.listSince) {
                ForEach(Since.allCases) { since in
                    Text(since.rawValue).tag(since)
                    if since == .now { Divider() }
                }
            }
            .labelsHidden()
            .fixedSize()
            .help("Open now, or everything something has happened to since, finished tasks too")
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 5) {
                    ForEach(words, id: \.word) { word in
                        Chip(word: word.word, count: word.count, colour: Color(puffin: word.colour),
                             on: model.listStates.contains(word.word)) {
                            if model.listStates.contains(word.word) {
                                model.listStates.remove(word.word)
                            } else {
                                model.listStates.insert(word.word)
                            }
                        }
                    }
                }
            }
            if model.listLoading { ProgressView().controlSize(.small).scaleEffect(0.7) }
            Text("\(count)").font(.caption).foregroundStyle(.secondary).monospacedDigit()
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").font(.system(size: 11)).foregroundStyle(.secondary)
                TextField("Filter", text: $query)
                    .textFieldStyle(.plain)
                    .focused($typing)
                    .onSubmit { if shown.indices.contains(chosen) { go(shown[chosen]) } }
                    .onKeyPress(.downArrow) { move(1) }
                    .onKeyPress(.upArrow) { move(-1) }
                    .onKeyPress(.escape) {
                        model.dismiss()
                        return .handled
                    }
            }
            .padding(.horizontal, 8)
            .frame(width: 180, height: 24)
            .background(Color.white.opacity(0.07), in: RoundedRectangle(cornerRadius: 6))
        }
        .font(.system(size: 12))
        .padding(.horizontal, 12)
        .frame(height: 40)
    }

    private func move(_ by: Int) -> KeyPress.Result {
        let rows = shown
        guard !rows.isEmpty else { return .handled }
        chosen = min(max(chosen + by, 0), rows.count - 1)
        return .handled
    }

    private func go(_ row: Row) {
        model.dismiss()
        Task { await model.open(row) }
    }
}

/// A status word to show or leave out. With none chosen every word shows.
private struct Chip: View {
    let word: String
    let count: Int
    let colour: Color
    let on: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 4) {
                Text(word).fontWeight(.semibold)
                Text("\(count)").opacity(0.7).monospacedDigit()
            }
            .font(.caption2)
            .foregroundStyle(on ? Color.black.opacity(0.85) : colour)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(colour.opacity(on ? 0.9 : 0.15), in: Capsule())
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(word), \(count)")
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// A row in two lines: what it is, then its pull request, how long it has
/// been as it is, and who it is with.
private struct DetailRow: View {
    let row: Row

    var body: some View {
        HStack(spacing: 10) {
            Badge(row: row)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 8) {
                    Text(row.name).fontWeight(.medium).lineLimit(1).truncationMode(.middle).layoutPriority(1)
                    if let threads = row.threads, threads > 0 {
                        Text("\(threads)").font(.caption).foregroundStyle(.red).help("Unresolved threads")
                    }
                    if let more = row.more, more > 0 {
                        Text("+\(more)").font(.caption).foregroundStyle(.secondary).help("More pull requests in the stack")
                    }
                    if let title = row.title, !title.isEmpty {
                        Text(title).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
                HStack(spacing: 6) {
                    if let url = row.pullRequest, let number = row.number {
                        Link("#\(number)", destination: url)
                    }
                    if let age = row.age, !age.isEmpty { Text(age) }
                    if let with = row.with, !with.isEmpty { Text(with).lineLimit(1) }
                }
                .font(.caption)
                .foregroundStyle(.secondary)
            }
            Spacer(minLength: 4)
            agent.frame(width: 16)
        }
        .font(.system(size: 12))
    }

    @ViewBuilder private var agent: some View {
        switch row.agent {
        case "working": ProgressView().controlSize(.small).scaleEffect(0.7)
        case "waiting": Image(systemName: "questionmark.circle.fill").foregroundStyle(.red)
        case "done": Image(systemName: "checkmark.circle").foregroundStyle(.secondary)
        default: Color.clear
        }
    }
}
