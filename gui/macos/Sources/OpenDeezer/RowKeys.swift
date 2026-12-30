import SwiftUI
import AppKit

// Song lists are rows in a scrolling page, not a system list, so they get a
// list's keys here: Tab reaches them, the arrows choose a row, Return plays it.
struct RowKeys: ViewModifier {
    let count: Int
    let current: Int?            // where the arrows start from
    @Binding var chosen: Int?    // nil while the list does not have the focus
    let open: (Int) -> Void
    @FocusState private var focused: Bool

    func body(content: Content) -> some View {
        content
            .focusable(count > 0, interactions: .edit)
            .focused($focused)
            .focusEffectDisabled() // the chosen row has the ring instead
            .onChange(of: focused) { chosen = focused && count > 0 ? min(current ?? 0, count - 1) : nil }
            .onChange(of: count) { if let i = chosen { chosen = count > 0 ? min(i, count - 1) : nil } }
            .onKeyPress(keys: [.upArrow, .downArrow]) { press in
                guard let i = chosen, press.modifiers.isDisjoint(with: [.command, .option, .control]) else { return .ignored }
                chosen = max(0, min(count - 1, press.key == .upArrow ? i - 1 : i + 1))
                return .handled
            }
            .onKeyPress(.return) {
                guard let i = chosen, i < count else { return .ignored }
                open(i)
                return .handled
            }
    }
}

extension View {
    /// The ring of the row chosen with the arrows; choosing it scrolls it into view.
    func chosenRow(_ on: Bool) -> some View {
        overlay {
            if on {
                RoundedRectangle(cornerRadius: 6)
                    .strokeBorder(Color(nsColor: .keyboardFocusIndicatorColor), lineWidth: 3)
                    .padding(.horizontal, 8)
                    .background(ScrollHere())
                    .allowsHitTesting(false)
            }
        }
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

private struct ScrollHere: NSViewRepresentable {
    final class Mark: NSView {
        override func layout() {
            super.layout()
            // One row of margin, so that the next one is already there to be chosen.
            scrollToVisible(bounds.insetBy(dx: 0, dy: -bounds.height))
        }
    }
    func makeNSView(context: Context) -> Mark { Mark() }
    func updateNSView(_ view: Mark, context: Context) {}
}
