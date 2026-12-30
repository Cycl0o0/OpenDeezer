# OpenDeezer Snap

The strictly confined `opendeezer` snap targets `core24` on amd64 and arm64.
Run `opendeezer` for GNOME (GTK4/libadwaita), `opendeezer.kde` for KDE (Qt6)
or `opendeezer.tui` in a terminal. The desktop clients share one Go core
archive. The recipe uses `make build` for the TUI and leaves the MCP server
out of the snap.

## Build from the repository root

For a local test before a release tag exists, run

```sh
packaging/snap/build.sh --local
```

This archives committed `HEAD`, overlays the working recipe and writes to
`packaging/snap/dist/local/`. Uncommitted application changes are excluded.
The snap and TUI use the recipe version. Desktop version strings come from
the source commit, so they can differ before the release bump.

For a release build, run `packaging/snap/build.sh` without arguments. It
requires the local tag matching the recipe version (for example
`v4.1.0`) and writes to `packaging/snap/dist/`. Both modes need Docker and
`curl` and use the pinned Canonical Snapcraft 8/core24 amd64 image.

For native Snapcraft on Ubuntu, use a temporary project directory so that
the source root contains the Makefile and the recipe is under `snap/`.
Choose `HEAD` for testing or the matching tag for a release.

```sh
project=$(mktemp -d)
git archive HEAD | tar -xf - -C "$project"
mkdir -p "$project/snap"
cp packaging/snap/snapcraft.yaml "$project/snap/snapcraft.yaml"
(cd "$project" && snapcraft pack)
review-tools.snap-review "$project"/opendeezer_*.snap
```

The recipe verifies the Go 1.26.12 toolchain checksum, checks the installed
TUI version and validates both desktop entries. Run the final command with
the `review-tools` snap installed to check the built package.

## Test on Ubuntu with snapd

For a local Docker build, run

```sh
sudo snap install --dangerous packaging/snap/dist/local/opendeezer_*.snap
snap connections opendeezer
opendeezer.tui --version
opendeezer
opendeezer.kde
opendeezer.tui
```

Run one client at a time. Test desktop login, playback, media keys, the
local control API, downloads and both Wayland and X11. Check that the TUI
uses the same login. Configuration and the ARL credential live under
`$SNAP_USER_COMMON/.config/opendeezer` across revisions.

All three apps declare `audio-playback` for output, `network` for streaming,
`network-bind` for the control API and `home` for user-selected files.
They provide the `mpris` slot for media controls. The desktop apps use the
GNOME extension for `desktop`, `desktop-legacy`, `gsettings`, `opengl`,
`wayland`, `x11` and the runtime, GPU and theme content plugs.

Snap Store registration, review and any requested MPRIS auto-connection
are separate maintainer steps.
