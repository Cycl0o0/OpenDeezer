import Foundation
import Network

/// The mobile engine keeps audio settings (quality, gapless, ReplayGain,
/// crossfade) in memory only, so they reset on relaunch. Persist them here and
/// re-apply after login so they survive a reboot.
enum AudioPrefs {
    private static let d = UserDefaults.standard
    private enum K {
        static let quality = "audio.quality"
        static let gapless = "audio.gapless"
        static let replayGain = "audio.replayGain"
        static let crossfade = "audio.crossfadeMs"
    }

    static var quality: Int {
        get { d.object(forKey: K.quality) as? Int ?? Engine.quality() }
        set { d.set(newValue, forKey: K.quality) }
    }
    static func savedWiFiQuality() -> Int {
        let level = quality
        if d.object(forKey: K.quality) == nil { d.set(level, forKey: K.quality) }
        return level
    }

    // A listener upgrading keeps the previous Wi-Fi setting. Mobile data
    // starts at standard quality even if Wi-Fi was lossless.
    static var cellularQuality: Int {
        get { d.integer(forKey: "audio.cellularQuality") }
        set { d.set(newValue, forKey: "audio.cellularQuality") }
    }

    static var wifiOnly: Bool {
        get { d.bool(forKey: "downloads.wifiOnly") }
        set { d.set(newValue, forKey: "downloads.wifiOnly") }
    }

    static var gapless: Bool {
        get { d.object(forKey: K.gapless) as? Bool ?? Engine.gapless() }
        set { d.set(newValue, forKey: K.gapless) }
    }
    static var replayGain: Bool {
        get { d.object(forKey: K.replayGain) as? Bool ?? Engine.replayGain() }
        set { d.set(newValue, forKey: K.replayGain) }
    }
    static var crossfadeMs: Int {
        get { d.object(forKey: K.crossfade) as? Int ?? Engine.crossfadeMS() }
        set { d.set(newValue, forKey: K.crossfade) }
    }

    /// Push the saved settings into the engine. Call once after Init succeeds.
    @MainActor static func applyOnLaunch() {
        DownloadNetwork.shared.apply()
        Engine.setGapless(gapless)
        Engine.setReplayGain(replayGain)
        Engine.setCrossfadeMS(crossfadeMs)
    }
}

struct DownloadRoute: Equatable {
    let online, wifi, cellular, costly: Bool

    var metered: Bool { costly || cellular }
    func permits(wifiOnly: Bool) -> Bool { online && (!wifiOnly || (wifi && !cellular)) }
    func quality(wifiLevel: Int, cellularLevel: Int) -> Int {
        cellular || !online ? cellularLevel : wifiLevel
    }
}

struct DownloadApproval: Equatable {
    let listener: String
    let revision: Int64
}

@MainActor
final class DownloadNetwork: ObservableObject {
    static let shared = DownloadNetwork()
    private let monitor = NWPathMonitor()
    private var last: NWPath?
    @Published private(set) var route = DownloadRoute(online: false, wifi: false, cellular: false, costly: true)
    @Published private(set) var revision: Int64 = 0

    private init() {
        // Until the first path arrives only local cache hits can succeed.
        apply()
        monitor.pathUpdateHandler = { [weak self] path in
            // The monitor delivers on main. Publish the new permission to Go
            // before a queued confirmation can run on the next turn.
            MainActor.assumeIsolated {
                guard let self, self.last != path else { return }
                self.last = path
                self.route = DownloadRoute(online: path.status == .satisfied,
                    wifi: path.usesInterfaceType(.wifi), cellular: path.usesInterfaceType(.cellular),
                    costly: path.isExpensive || path.isConstrained)
                self.apply(replaced: true)
            }
        }
        monitor.start(queue: .main)
    }

    var allowed: Bool { route.permits(wifiOnly: AudioPrefs.wifiOnly) }

    var reason: String {
        route.online ? String(localized: "Connect to Wi-Fi to download.") : String(localized: "No Internet Connection")
    }

    func apply(replaced: Bool = false) {
        revision = Engine.updateDownloadNetwork(allowed, route.metered, replaced)
        guard !Engine.libraryListener.isEmpty else { return }
        let wifi = AudioPrefs.savedWiFiQuality()
        Engine.setQuality(route.quality(wifiLevel: wifi, cellularLevel: AudioPrefs.cellularQuality))
    }

    func capture() -> DownloadApproval {
        // A profile rebind can advance Go's revision even on an unchanged path.
        revision = Engine.updateDownloadNetwork(allowed, route.metered, false)
        return DownloadApproval(listener: Engine.libraryListener, revision: revision)
    }
}
