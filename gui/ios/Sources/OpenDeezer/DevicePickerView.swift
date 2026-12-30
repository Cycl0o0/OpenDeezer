import SwiftUI
import Odmobile

/// OpenDeezer Connect device picker — discovers LAN peers and routes
/// playback to them (AirPlay-style, but talking to the app's own control API).
struct DevicePickerView: View {
    @EnvironmentObject private var player: PlayerController
    @Environment(\.dismiss) private var dismiss

    @State private var devices: [Device] = []
    @State private var isScanning = false
    @State private var refreshID = 0
    @State private var scanID: Int32 = 0
    @State private var connectingAddr: String?
    @State private var showConnectionError = false
    private let isPad = UIDevice.current.userInterfaceIdiom == .pad
    // Pairing prompt: the device that refused the connect is kept across the
    // prompt, so a refused code can be typed again for the same address.
    @State private var pairingDevice: Device?
    @State private var pairingCode = ""
    @State private var pairingRejected = false
    @State private var showPairing = false
    // The prompt for the address of a player in the tailnet. A refused address
    // stays in the field, to be corrected.
    @State private var address = ""
    @State private var addressRefused = false
    @State private var showAddress = false
    private var nearby: [Device] { devices.filter { !$0.isTailnet } }
    private var players: [Device] { devices.filter(\.isTailnet) }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    Button {
                        Task {
                            await player.disconnect()
                            dismiss()
                        }
                    } label: {
                        HStack {
                            Image(systemName: isPad ? "ipad" : "iphone")
                                .foregroundStyle(Palette.accent)
                                .accessibilityHidden(true)
                            Text(isPad ? "This iPad" : "This iPhone").foregroundStyle(Color.primary)
                            Spacer()
                            if player.connectedDeviceAddr.isEmpty {
                                Image(systemName: "checkmark").foregroundStyle(Palette.accent).accessibilityHidden(true)
                            }
                        }
                    }
                    .disabled(connectingAddr != nil)
                    .accessibilityAddTraits(player.connectedDeviceAddr.isEmpty ? .isSelected : [])
                }

                Section("Nearby devices") {
                    if nearby.isEmpty {
                        HStack {
                            Text(isScanning ? String(localized: "Searching…") : String(localized: "No devices found"))
                                .foregroundStyle(.secondary)
                            Spacer()
                            if isScanning {
                                ProgressView()
                            } else {
                                Button {
                                    refreshID += 1
                                } label: {
                                    Image(systemName: "arrow.clockwise").tapTarget()
                                }
                                .accessibilityLabel("Retry")
                            }
                        }
                    }
                    ForEach(nearby) { row($0) }
                }

                Section {
                    ForEach(players) { device in
                        row(device)
                            .disabled(device.reachable != true)
                            .swipeActions {
                                Button("Remove", role: .destructive) { remove(device) }
                            }
                            .contextMenu {
                                Button("Remove", systemImage: "trash", role: .destructive) { remove(device) }
                            }
                    }
                    Button("Add a player") {
                        addressRefused = false
                        showAddress = true
                    }
                } header: {
                    Text(verbatim: "Tailscale")
                } footer: {
                    Text(players.isEmpty ? "Tailscale has to be connected on this device too."
                         : "Over Tailscale you control what a player is playing. Its settings decide whether you may also choose the songs.")
                }
            }
            .navigationTitle("Devices")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Done") { dismiss() }
                }
            }
            .task(id: refreshID) { await scan() }
            .onDisappear { cancelScan() }
            .refreshable { refreshID += 1 }
            .alert("Devices", isPresented: $showConnectionError) {
                Button("Done", role: .cancel) {}
            } message: {
                Text("Try again later.")
            }
            .alert("Pairing required", isPresented: $showPairing, presenting: pairingDevice) { device in
                TextField(String(), text: $pairingCode)
                    // The iPad's number pad floats over the question and takes the first tap on Connect.
                    .keyboardType(isPad ? .numbersAndPunctuation : .numberPad)
                    .autocorrectionDisabled()
                Button("Cancel", role: .cancel) { pairingCode = "" }
                Button("Connect") {
                    let code = pairingCode
                    pairingCode = ""
                    Task { await pair(with: device, code: code) }
                }
                .disabled(pairingCode.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            } message: { device in
                if device.isTailnet {
                    if pairingRejected {
                        Text("That code was not accepted. Open pairing on the player again and type the new code.")
                    } else {
                        Text("Open pairing on the player and type its 6-digit code:")
                    }
                } else if pairingRejected {
                    Text("That code was not accepted. Check that the phone remote is on there and type the code it shows now.")
                } else {
                    Text("This device requires pairing. Turn on the phone remote there and type its 6-digit code:")
                }
            }
            .alert("Address of a player", isPresented: $showAddress) {
                TextField(String("https://desk.example.ts.net:8443"), text: $address)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("Cancel", role: .cancel) { address = "" }
                Button("Add") { Task { await addPlayer() } }
                    .disabled(address.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            } message: {
                if addressRefused { Text("Type the full HTTPS address the player shows.") }
            }
        }
    }

    private func row(_ device: Device) -> some View {
        Button {
            Task { await connect(to: device) }
        } label: {
            HStack {
                Image(systemName: device.symbol).foregroundStyle(Palette.accent).accessibilityHidden(true)
                VStack(alignment: .leading) {
                    // An address breaks after a dot, without the hyphen a long word gets.
                    Text(device.isTailnet ? device.name.replacing(".", with: ".\u{200B}") : device.name)
                        .foregroundStyle(device.reachable == false ? Color.secondary : Color.primary)
                    Text(device.typeLabel).font(.caption).foregroundStyle(Color.secondary)
                }
                Spacer()
                if connectingAddr == device.addr {
                    ProgressView()
                } else if player.connectedDeviceAddr == device.addr {
                    Image(systemName: "checkmark").foregroundStyle(Palette.accent).accessibilityHidden(true)
                }
            }
        }
        .disabled(connectingAddr != nil)
        .accessibilityAddTraits(player.connectedDeviceAddr == device.addr ? .isSelected : [])
    }

    private func addPlayer() async {
        if await Engine.addTailnetPlayer(address) {
            address = ""
            refreshID += 1
        } else {
            addressRefused = true
            showAddress = true
        }
    }

    private func remove(_ device: Device) {
        devices.removeAll { $0 == device }
        Task { await Engine.removeTailnetPlayer(device.addr) }
    }

    /// Routes playback to `device`. A device that only accepts paired
    /// controllers gets the code prompt instead of the generic failure.
    private func connect(to device: Device) async {
        connectingAddr = device.addr
        let ok = await player.connect(to: device)
        connectingAddr = nil
        if ok {
            dismiss()
        } else if Engine.connectNeedsPairing() {
            pairingDevice = device
            pairingRejected = false
            showPairing = true
        } else {
            showConnectionError = true
        }
    }

    /// Trades the typed code for a pairing, then connects as a plain tap does.
    /// The engine only says yes or no, so a refusal reopens the prompt.
    private func pair(with device: Device, code: String) async {
        connectingAddr = device.addr
        let epoch = SessionStore.shared.listenerEpoch
        let paired = await Engine.pairDevice(device.addr, code: Self.asciiDigits(code))
        // Signed out or on another profile by now: that session must not get the device.
        guard epoch == SessionStore.shared.listenerEpoch else { return }
        guard paired else {
            connectingAddr = nil
            pairingRejected = true
            showPairing = true
            return
        }
        await connect(to: device)
    }

    /// The player shows its code in ASCII digits; a number pad set to another
    /// numeral system (Arabic, Devanagari) types the same digits differently.
    private static func asciiDigits(_ code: String) -> String {
        String(code.map { c in
            c.wholeNumberValue.flatMap { (0...9).contains($0) ? Character(String($0)) : nil } ?? c
        })
    }

    private func cancelScan() {
        OdmobileCancelDeviceScan(scanID)
        scanID = 0
        isScanning = false
    }

    private func scan() async {
        guard !Task.isCancelled else { return }
        cancelScan()
        let id = OdmobileNewDeviceScan()
        scanID = id
        isScanning = true
        let result = await Engine.discoverDevices(id, timeoutMs: 1200)
        guard scanID == id else { return }
        if !Task.isCancelled { devices = result }
        cancelScan()
    }
}
