import Foundation

/// A tmux window's layout, read from the string tmux describes it with:
/// where each pane is, in cells, and the edges between them.
struct Layout: Equatable {
    struct Box: Equatable, Identifiable {
        var id: String  // the pane, as tmux names it: %12
        var x, y, width, height: Int
    }

    /// The edge between two panes: the cell tmux leaves between them.
    struct Divider: Equatable, Identifiable {
        var x, y, length: Int
        var vertical: Bool
        var id: String { "\(vertical ? "v" : "h")\(x),\(y),\(length)" }
    }

    private indirect enum Node: Equatable {
        case pane(Box)
        case split(sideBySide: Bool, x: Int, y: Int, width: Int, height: Int, children: [Node])
    }

    private(set) var boxes: [Box] = []
    private(set) var dividers: [Divider] = []
    private var root: Node?

    /// A window with nothing in it yet.
    init() {}

    /// `b25d,80x24,0,0{40x24,0,0,1,39x24,41,0,2}`: a checksum, then a cell
    /// that is a pane, or panes side by side in braces, or one over another
    /// in brackets.
    init?(_ text: String) {
        guard let comma = text.firstIndex(of: ",") else { return nil }
        var rest = Substring(text[text.index(after: comma)...])
        guard let node = parse(&rest), rest.isEmpty else { return nil }
        root = node
    }

    /// The pane a divider is the far edge of: the one to resize to move it.
    func pane(before divider: Divider) -> Box? {
        boxes.first {
            divider.vertical
                ? $0.x + $0.width == divider.x && $0.y >= divider.y && $0.y < divider.y + divider.length
                : $0.y + $0.height == divider.y && $0.x >= divider.x && $0.x < divider.x + divider.length
        }
    }

    private mutating func parse(_ rest: inout Substring) -> Node? {
        func number(_ rest: inout Substring) -> Int? {
            let digits = rest.prefix { $0.isNumber }
            guard let value = Int(digits) else { return nil }
            rest = rest.dropFirst(digits.count)
            return value
        }
        func skip(_ character: Character, _ rest: inout Substring) -> Bool {
            guard rest.first == character else { return false }
            rest = rest.dropFirst()
            return true
        }
        guard let width = number(&rest), skip("x", &rest), let height = number(&rest), skip(",", &rest),
              let x = number(&rest), skip(",", &rest), let y = number(&rest) else { return nil }
        if skip(",", &rest) {
            guard let pane = number(&rest) else { return nil }
            let box = Box(id: "%\(pane)", x: x, y: y, width: width, height: height)
            boxes.append(box)
            return .pane(box)
        }
        guard rest.first == "{" || rest.first == "[" else { return nil }
        let sideBySide = rest.first == "{"
        rest = rest.dropFirst()
        var children: [Node] = []
        var edge: Int?  // where the child before this one ended
        repeat {
            guard let child = parse(&rest) else { return nil }
            if let edge {
                dividers.append(sideBySide
                    ? Divider(x: edge, y: y, length: height, vertical: true)
                    : Divider(x: x, y: edge, length: width, vertical: false))
            }
            switch child {
            case let .pane(box): edge = sideBySide ? box.x + box.width : box.y + box.height
            case let .split(_, cx, cy, cw, ch, _): edge = sideBySide ? cx + cw : cy + ch
            }
            children.append(child)
        } while skip(",", &rest)
        guard skip(sideBySide ? "}" : "]", &rest) else { return nil }
        return .split(sideBySide: sideBySide, x: x, y: y, width: width, height: height, children: children)
    }

    // MARK: On the screen

    /// The most panes one over another anywhere in the window.
    var stack: Int {
        func deep(_ node: Node) -> Int {
            switch node {
            case .pane: 1
            case let .split(sideBySide, _, _, _, _, children):
                sideBySide ? children.map(deep).max() ?? 1 : children.map(deep).reduce(0, +)
            }
        }
        return root.map(deep) ?? 1
    }

    /// How many rows to tell tmux the window has, for a height in points.
    /// The row tmux leaves between a pane and the one under it is drawn as a
    /// gap that is not a row tall, so the answer depends on how many panes
    /// are one over another: the tallest column fits exactly, and a shorter
    /// one has room to spare.
    func rows(in height: CGFloat, cell: CGFloat, gap: CGFloat) -> Int {
        let between = stack - 1
        return Int((height - CGFloat(between) * gap) / cell) + between
    }

    struct Placed {
        struct Pane: Identifiable {
            var box: Box
            var terminal: CGRect
            var id: String { box.id }
        }

        struct Edge: Identifiable {
            var divider: Divider
            var line: CGRect
            var id: String { divider.id }
        }

        var panes: [Pane] = []
        var edges: [Edge] = []
    }

    /// Where everything goes, in points. Across, a pane is where its cells
    /// are. Down, it is under whatever is over it, with a gap between two
    /// and a line along the middle of the gap.
    func placed(cell: CGSize, gap: CGFloat) -> Placed {
        var out = Placed()
        @discardableResult
        func place(_ node: Node, top: CGFloat) -> CGFloat {
            switch node {
            case let .pane(box):
                let rows = CGFloat(box.height) * cell.height
                out.panes.append(Placed.Pane(box: box, terminal: CGRect(
                    x: CGFloat(box.x) * cell.width, y: top, width: CGFloat(box.width) * cell.width, height: rows)))
                return rows
            case let .split(sideBySide, x, y, width, _, children):
                var edge: Int?
                if sideBySide {
                    let heights = children.map { place($0, top: top) }
                    let tall = heights.max() ?? 0
                    for child in children {
                        if let edge {
                            out.edges.append(Placed.Edge(
                                divider: dividers.first { $0.vertical && $0.x == edge && $0.y == y } ?? Divider(x: edge, y: y, length: 0, vertical: true),
                                line: CGRect(x: (CGFloat(edge) + 0.5) * cell.width, y: top, width: 1, height: tall)))
                        }
                        switch child {
                        case let .pane(box): edge = box.x + box.width
                        case let .split(_, cx, _, cw, _, _): edge = cx + cw
                        }
                    }
                    return tall
                }
                var down = top
                for child in children {
                    if let edge {
                        out.edges.append(Placed.Edge(
                            divider: dividers.first { !$0.vertical && $0.y == edge && $0.x == x } ?? Divider(x: x, y: edge, length: 0, vertical: false),
                            line: CGRect(x: CGFloat(x) * cell.width, y: down + (gap / 2).rounded(.down), width: CGFloat(width) * cell.width, height: 1)))
                        down += gap
                    }
                    down += place(child, top: down)
                    switch child {
                    case let .pane(box): edge = box.y + box.height
                    case let .split(_, _, cy, _, ch, _): edge = cy + ch
                    }
                }
                return down - top
            }
        }
        if let root { place(root, top: 0) }
        return out
    }
}
