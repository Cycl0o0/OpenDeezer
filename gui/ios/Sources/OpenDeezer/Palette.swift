import SwiftUI
import UIKit

/// The app's own colors. Backgrounds and text are the system's, so they follow
/// light, dark and Increase Contrast; only the accent is ours: Deezer purple,
/// in a tone that stays readable on each background.
enum Palette {
    /// Purple text and icons.
    static let accent = tone(light: 0x7B1FD6, dark: 0xC08BFF, lightContrast: 0x5A0FA8, darkContrast: 0xDDC2FF)
    /// Purple under white text or icons, and slider and switch fills. On dark it has to stand out from
    /// both the white text and the background: no tone does better than this one with Increase Contrast.
    static let fill = tone(light: 0x8A1FE6, dark: 0x9B40F2, lightContrast: 0x6A12B8, darkContrast: 0x9B40F2)
    static let error = tone(light: 0xB3261E, dark: 0xFF8A80, lightContrast: 0x8C1D18, darkContrast: 0xFFB4AB)
    /// Cards and missing artwork.
    static let card = Color(.secondarySystemBackground)
    /// Secondary text over `ArtworkBackdrop`, where `.secondary` is too faint.
    static let onArtwork = Color.primary.opacity(0.65)

    static let miniPlayerHeight: CGFloat = 56

    private static func tone(light: UInt32, dark: UInt32, lightContrast: UInt32, darkContrast: UInt32) -> Color {
        Color(UIColor { traits in
            let high = traits.accessibilityContrast == .high
            let hex = traits.userInterfaceStyle == .dark ? (high ? darkContrast : dark)
                                                         : (high ? lightContrast : light)
            return UIColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                           blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
        })
    }
}

/// The current cover, blurred under a veil of the system background: black or
/// white text stays readable on any cover. Plain with Reduce Transparency.
struct ArtworkBackdrop: View {
    let artwork: UIImage?
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency

    var body: some View {
        ZStack {
            Color(.systemBackground)
            if let artwork, !reduceTransparency {
                Image(uiImage: artwork)
                    .resizable()
                    .scaledToFill()
                    .blur(radius: 60)
                    .overlay(Color(.systemBackground).opacity(0.8))
            }
        }
        .ignoresSafeArea()
        .accessibilityHidden(true)
    }
}

private struct MotionAnimation<V: Equatable>: ViewModifier {
    let animation: Animation
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.animation(reduceMotion ? nil : animation, value: value)
    }
}

extension View {
    /// `.animation`, except with Reduce Motion.
    func motion<V: Equatable>(_ animation: Animation, value: V) -> some View {
        modifier(MotionAnimation(animation: animation, value: value))
    }

    /// Gives an icon button the 44 pt that a finger needs.
    func tapTarget() -> some View {
        frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
    }
}
