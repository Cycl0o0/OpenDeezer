import SwiftUI

/// What the panel beside the page shows. Unlike a sheet, it leaves the page and the
/// player bar usable.
enum SidePanel { case queue, lyrics }

struct SidePanelView: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        Group {
            switch app.panel {
            case .queue: UpNextView()
            case .lyrics: LyricsView(clock: app.clock)
            case nil: EmptyView()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(DZ.windowBG)
        .onExitCommand { app.panel = nil }
    }
}

extension AppState {
    /// On while `panel` is open; for a menu item or a button that opens and closes it.
    func showing(_ panel: SidePanel) -> Binding<Bool> {
        Binding(get: { self.panel == panel }, set: { self.panel = $0 ? panel : nil })
    }
}
