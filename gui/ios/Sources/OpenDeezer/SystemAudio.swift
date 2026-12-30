import AVKit
import MediaPlayer
import SwiftUI

/// The iPhone's or iPad's own volume, the one its buttons change.
/// (The simulator has none, and says so.)
struct SystemVolumeSlider: UIViewRepresentable {
    func makeUIView(context: Context) -> UIView {
        let view = CenteredVolumeView(frame: .zero)
        view.tintColor = UIColor(Palette.fill)
        return view
    }

    func updateUIView(_ view: UIView, context: Context) {}

    /// The system places its slider for a view that also holds a route button.
    private final class CenteredVolumeView: MPVolumeView {
        override func volumeSliderRect(forBounds bounds: CGRect) -> CGRect { bounds }
        override func routeButtonRect(forBounds bounds: CGRect) -> CGRect { .zero }

        override func layoutSubviews() {
            super.layoutSubviews()
            for view in subviews {
                if let slider = view as? UISlider { slider.accessibilityLabel = String(localized: "Volume") }
                // "No volume available", for an output with a fixed one: white by default.
                if let label = view as? UILabel { label.textColor = .label }
            }
        }
    }
}

/// The system's AirPlay button: speakers, headphones and TVs for the sound of this device.
struct AirPlayButton: UIViewRepresentable {
    func makeUIView(context: Context) -> AVRoutePickerView {
        let view = AVRoutePickerView()
        view.tintColor = .label
        view.activeTintColor = UIColor(Palette.accent)
        return view
    }

    func updateUIView(_ view: AVRoutePickerView, context: Context) {}
}
