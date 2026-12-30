// The eight OpenDeezer clients, in the fixed order every section uses.
// Asset names are the files attached to each GitHub release; links go through
// releases/latest so a new release never needs a site change.

export const REPO = 'https://github.com/Cycl0o0/OpenDeezer';
export const LATEST = `${REPO}/releases/latest`;
export const asset = (name: string) => `${LATEST}/download/${name}`;

export type Build = { label: string; file: string };

export type Client = {
  id: string;
  /** Engraved selector legend: short, upper-cased by CSS. */
  legend: string;
  /** Dot-matrix readout in the display window. */
  readout: string;
  name: string;
  stack: string;
  /** Architectures, as a monospaced run. */
  arch: string[];
  requires: string;
  primary: Build;
  others: Build[];
  /** One line on how to install it, shown under the download key. */
  install: string;
  /** Optional command the visitor can copy. */
  command?: string;
};

export const clients: Client[] = [
  {
    id: 'terminal',
    legend: 'Terminal',
    readout: 'TERMINAL',
    name: 'Terminal client',
    stack: 'Go · Bubble Tea',
    arch: ['linux amd64', 'linux arm64', 'macos arm64', 'macos amd64', 'windows amd64'],
    requires: 'Any terminal; album art needs 256 colours or truecolor.',
    primary: { label: 'Linux amd64', file: 'opendeezer-tui-linux-amd64' },
    others: [
      { label: 'Linux arm64', file: 'opendeezer-tui-linux-arm64' },
      { label: 'macOS Apple Silicon', file: 'opendeezer-tui-darwin-arm64' },
      { label: 'macOS Intel', file: 'opendeezer-tui-darwin-amd64' },
      { label: 'Windows amd64', file: 'opendeezer-tui-windows-amd64.exe' },
    ],
    install: 'A single binary. Or use a package manager:',
    command: 'brew install cycl0o0/tap/opendeezer',
  },
  {
    id: 'macos',
    legend: 'macOS',
    readout: 'MACOS',
    name: 'macOS',
    stack: 'SwiftUI · Liquid Glass',
    arch: ['universal: Apple Silicon + Intel'],
    requires: 'macOS 26 Tahoe or later. Signed and notarized.',
    primary: { label: 'macOS', file: 'OpenDeezer-macos-universal.zip' },
    others: [],
    install: 'Unzip and move OpenDeezer to Applications.',
  },
  {
    id: 'linux',
    legend: 'Linux',
    readout: 'LINUX',
    name: 'Linux',
    stack: 'Picks GTK4 or Qt6 for your desktop',
    arch: ['x86_64', 'aarch64'],
    requires: 'Qt on KDE-family desktops, GTK4 and libadwaita elsewhere.',
    primary: { label: 'Linux x86_64', file: 'OpenDeezer-linux-x86_64.tar.gz' },
    others: [{ label: 'Linux aarch64', file: 'OpenDeezer-linux-aarch64.tar.gz' }],
    install: 'Extract and run opendeezer; it picks the toolkit for your desktop.',
  },
  {
    id: 'gnome',
    legend: 'GNOME',
    readout: 'GNOME',
    name: 'GNOME',
    stack: 'GTK4 · libadwaita',
    arch: ['x86_64', 'aarch64'],
    requires: 'GTK 4.10+ and libadwaita 1.5+.',
    primary: { label: 'GNOME x86_64', file: 'OpenDeezer-gnome-x86_64' },
    others: [{ label: 'GNOME aarch64', file: 'OpenDeezer-gnome-aarch64' }],
    install: 'One executable: mark it executable and run it.',
  },
  {
    id: 'kde',
    legend: 'KDE',
    readout: 'KDE',
    name: 'KDE',
    stack: 'Qt6 Widgets · Breeze',
    arch: ['x86_64', 'aarch64'],
    requires: 'Qt 6 with Qt WebEngine for the sign-in page.',
    primary: { label: 'KDE x86_64', file: 'OpenDeezer-kde-x86_64' },
    others: [{ label: 'KDE aarch64', file: 'OpenDeezer-kde-aarch64' }],
    install: 'One executable: mark it executable and run it.',
  },
  {
    id: 'windows',
    legend: 'Windows',
    readout: 'WINDOWS',
    name: 'Windows',
    stack: 'WinUI 3 · .NET 8 · Fluent',
    arch: ['x64'],
    requires: 'Windows 10 1809 or later, or Windows 11.',
    primary: { label: 'Windows', file: 'OpenDeezer-windows-x64.zip' },
    others: [],
    install: 'Unzip and run OpenDeezer.exe. The terminal client is also on WinGet:',
    command: 'winget install Cycl0o0.OpenDeezer',
  },
  {
    id: 'android',
    legend: 'Android',
    readout: 'ANDROID',
    name: 'Android and Android TV',
    stack: 'Kotlin · Jetpack Compose',
    arch: ['arm64-v8a', 'armeabi-v7a', 'x86_64', 'x86'],
    requires: 'Android 7.0 or later. The TV build is driven by the remote.',
    primary: { label: 'Android', file: 'OpenDeezer-android.apk' },
    others: [
      { label: 'Android TV', file: 'OpenDeezer-androidtv.apk' },
      { label: 'arm64-v8a only', file: 'OpenDeezer-android-arm64-v8a.apk' },
    ],
    install: 'Install the APK. An F-Droid listing is in preparation.',
  },
  {
    id: 'ios',
    legend: 'iOS',
    readout: 'IOS',
    name: 'iPhone',
    stack: 'SwiftUI · Liquid Glass',
    arch: ['iPhone', 'iPad'],
    requires: 'iOS 17 or later; Liquid Glass needs iOS 26. The build is unsigned.',
    primary: { label: 'iPhone', file: 'OpenDeezer-ios-unsigned.ipa' },
    others: [],
    install: 'Sideload it with AltStore or Sideloadly, or build it with your own team in Xcode.',
  },
];

/** Terminal client package managers, as shipped today. */
export const packageManagers = [
  { name: 'Homebrew', os: 'macOS, Linux', command: 'brew install cycl0o0/tap/opendeezer' },
  { name: 'AUR', os: 'Arch Linux', command: 'yay -S opendeezer' },
  {
    name: 'Scoop',
    os: 'Windows',
    command: 'scoop bucket add cycl0o0 https://github.com/Cycl0o0/scoop-bucket\nscoop install opendeezer',
  },
  { name: 'WinGet', os: 'Windows', command: 'winget install Cycl0o0.OpenDeezer' },
];
