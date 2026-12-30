import SwiftUI
import AppKit

// DZ — the app's colors. Backgrounds, text and separators are the system's, so
// they follow light, dark and Increase Contrast. Only the accent is ours:
// Deezer purple, in a tone that stays readable on each background.
enum DZ {
    /// Purple text and icons.
    static let accent = tone(light: 0x7B1FD6, dark: 0xC08BFF,
                             lightContrast: 0x5A0FA8, darkContrast: 0xDDC2FF)
    /// Purple under white text or icons, and slider and switch fills. On dark it
    /// has to stand out from both the white text and the background: no tone does
    /// better than this one with Increase Contrast.
    static let fill = tone(light: 0x8A1FE6, dark: 0x9B40F2,
                           lightContrast: 0x6A12B8, darkContrast: 0x9B40F2)

    static let windowBG = Color(nsColor: .windowBackgroundColor)
    static let panelBG  = Color(nsColor: .quaternarySystemFill) // cards, missing artwork
    static let nowTint  = accent.opacity(0.14)                  // row of the playing track
    static let hover    = Color.primary.opacity(0.06)
    static let textPri  = Color.primary
    static let textSec  = Color.secondary
    static let hairline = Color(nsColor: .separatorColor)

    private static func tone(light: UInt32, dark: UInt32,
                             lightContrast: UInt32, darkContrast: UInt32) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            switch appearance.bestMatch(from: [.aqua, .darkAqua, .accessibilityHighContrastAqua,
                                               .accessibilityHighContrastDarkAqua]) {
            case .darkAqua: return rgb(dark)
            case .accessibilityHighContrastAqua: return rgb(lightContrast)
            case .accessibilityHighContrastDarkAqua: return rgb(darkContrast)
            default: return rgb(light)
            }
        })
    }

    private static func rgb(_ hex: UInt32) -> NSColor {
        NSColor(srgbRed: CGFloat((hex >> 16) & 0xFF) / 255,
                green: CGFloat((hex >> 8) & 0xFF) / 255,
                blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}

extension View {
    /// Turns a whole row into one button: it works from the keyboard, and
    /// VoiceOver reads it as a single item and says when it is the current one.
    func rowButton(isCurrent: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) { self }
            .buttonStyle(.plain)
            .accessibilityAddTraits(isCurrent ? .isSelected : [])
    }
}
