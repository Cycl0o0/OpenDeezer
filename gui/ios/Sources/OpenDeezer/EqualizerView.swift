import SwiftUI

/// 10-band graphic equalizer + mono downmix, pushed from Settings. All DSP
/// state lives in the engine — which persists it itself and flips the preset
/// to "custom" on any manual band edit — so this view only renders controls,
/// forwards changes, and re-reads state when it opens (another client may
/// have changed it).
struct EqualizerView: View {
    @State private var enabled = false
    @State private var mono = false
    @State private var preset = "flat"
    @State private var presets: [String] = []
    @State private var gains: [Double] = Array(repeating: 0, count: 10)
    @State private var bands: [Double] = [31.5, 63, 125, 250, 500, 1000, 2000, 4000, 8000, 16000]
    @State private var preamp: Double = 0

    /// True while engine state is being applied to the controls, so their
    /// onChange handlers don't echo the values straight back. Best-effort —
    /// a stray echo is harmless because every EQ set is idempotent.
    @State private var syncing = false
    /// Last time a live drag value was forwarded, keyed by band index
    /// (`preampIndex` for the preamp). Sliders fire continuously during a
    /// drag, so live updates are coalesced to ~30/s; the final value is
    /// always sent when the drag ends.
    @State private var lastSend: [Int: Date] = [:]

    private let preampIndex = -1
    private let minSendInterval: TimeInterval = 1.0 / 30

    var body: some View {
        List {
            Section {
                Toggle("Equalizer", isOn: $enabled).tint(Palette.fill)
                    .onChange(of: enabled) { _, value in
                        guard !syncing else { return }
                        Engine.setEQEnabled(value)
                    }
                Picker("Preset", selection: $preset) {
                    ForEach(pickerPresets, id: \.self) { name in
                        Text(presetLabel(name)).tag(name)
                    }
                }
                .pickerStyle(.menu)
                .onChange(of: preset) { _, value in
                    // "custom" is a state the engine enters on band edits,
                    // not a preset you can apply — skip it (and echoes).
                    guard !syncing, value != "custom" else { return }
                    Engine.setEQPreset(value)
                    Task { await refresh() } // pull the preset's band gains
                }
            } footer: {
                Text("Adjusting a band switches the preset to Custom.")
            }

            Section("Bands") {
                ForEach(gains.indices, id: \.self) { index in
                    GainRow(name: bandLabel(index), gain: bandBinding(index)) {
                        Engine.setEQBand(index: index, gainDb: gains[index])
                    }
                }
            }

            Section {
                GainRow(name: String(localized: "Preamp"), gain: preampBinding) {
                    Engine.setEQPreamp(preamp)
                }
            } footer: {
                Text("Lower the preamp if boosted bands make loud tracks clip.")
            }

            Section {
                Toggle("Mono Audio", isOn: $mono).tint(Palette.fill)
                    .onChange(of: mono) { _, value in
                        guard !syncing else { return }
                        Engine.setEQMono(value)
                    }
            } header: {
                Text("Accessibility")
            } footer: {
                Text("Play the same mix in both channels. Works independently of the equalizer.")
            }
        }
        .navigationTitle("Equalizer")
        .navigationBarTitleDisplayMode(.inline)
        .task { await refresh() }
    }

    // MARK: - Live-drag bindings (throttled)

    private func bandBinding(_ index: Int) -> Binding<Double> {
        Binding {
            gains[index]
        } set: { value in
            gains[index] = value
            preset = "custom" // the engine flips too; mirror it immediately
            if throttleAllows(index) { Engine.setEQBand(index: index, gainDb: value) }
        }
    }

    private var preampBinding: Binding<Double> {
        Binding {
            preamp
        } set: { value in
            preamp = value
            if throttleAllows(preampIndex) { Engine.setEQPreamp(value) }
        }
    }

    /// Rate-limits live drag updates for one slider to ~30/s.
    private func throttleAllows(_ key: Int) -> Bool {
        let now = Date()
        guard now.timeIntervalSince(lastSend[key] ?? .distantPast) >= minSendInterval else { return false }
        lastSend[key] = now
        return true
    }

    // MARK: - State / formatting

    private func refresh() async {
        guard let state = await Engine.eqState() else { return }
        syncing = true
        enabled = state.enabled
        mono = state.mono
        preset = state.preset
        presets = state.presets
        gains = state.gainsDb
        if !state.bands.isEmpty { bands = state.bands }
        preamp = state.preampDb
        // Clear after the pending view update so the onChange handlers fired
        // by the assignments above still see syncing == true.
        Task { @MainActor in syncing = false }
    }

    /// Engine presets plus the engine-managed "custom" state so the picker
    /// always has a row to select when the user has edited bands.
    private var pickerPresets: [String] {
        guard !presets.isEmpty else { return [preset] }
        return presets.contains("custom") ? presets : presets + ["custom"]
    }

    /// "bass-boost" → "Bass Boost".
    private func presetLabel(_ name: String) -> String {
        let titled = name.split(separator: "-")
            .map { $0.prefix(1).uppercased() + $0.dropFirst() }
            .joined(separator: " ")
        return String(localized: String.LocalizationValue(titled))
    }

    /// Band center with its unit, as the reader's language writes it: "31 Hz", "1 kHz".
    private func bandLabel(_ index: Int) -> String {
        guard index < bands.count else { return "" }
        let hz = bands[index]
        let center = hz >= 1000 ? Measurement(value: hz / 1000, unit: UnitFrequency.kilohertz)
                                : Measurement(value: hz.rounded(.down), unit: UnitFrequency.hertz)
        return center.formatted(.measurement(width: .abbreviated, usage: .asProvided,
                                             numberFormatStyle: .number.precision(.fractionLength(0))))
    }
}

/// One gain: name, slider, value. Ten 44 pt columns don't fit across an iPhone,
/// so each band has a row of its own, as wide as the list; the slider moves
/// under the text at the accessibility text sizes.
private struct GainRow: View {
    let name: String
    @Binding var gain: Double
    /// Called when the drag ends, to send the final value.
    let onEnd: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .subheadline) private var nameWidth = 58
    @ScaledMetric(relativeTo: .subheadline) private var valueWidth = 62

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                VStack(alignment: .leading, spacing: 4) {
                    HStack { nameText; Spacer(); valueText }
                    slider
                }
            } else {
                HStack(spacing: 10) {
                    nameText.frame(minWidth: nameWidth, alignment: .leading)
                    slider
                    valueText.frame(minWidth: valueWidth, alignment: .trailing)
                }
            }
        }
        .font(.subheadline)
        .frame(minHeight: 44)
        .listRowInsets(EdgeInsets(top: 4, leading: 16, bottom: 4, trailing: 16))
    }

    private var nameText: some View { Text(name).lineLimit(1).accessibilityHidden(true) }
    private var valueText: some View {
        Text("\(gainText) dB").monospacedDigit().lineLimit(1)
            .foregroundStyle(.secondary).accessibilityHidden(true)
    }
    private var slider: some View {
        Slider(value: $gain, in: -12...12, step: 0.5) { editing in
            if !editing { onEnd() }
        }
        .tint(Palette.fill)
        .accessibilityLabel(name)
        .accessibilityValue(String(localized: "\(gainText) dB"))
    }

    /// Signed compact dB: "+4.5", "-6", "0".
    private var gainText: String { gain == 0 ? "0" : String(format: "%+g", gain) }
}
