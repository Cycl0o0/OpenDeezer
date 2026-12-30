# OpenDeezer — native GNOME (GTK4 + libadwaita) front-end.
#
# The Go engine archive (lib/libdeezercore.a + lib/libdeezercore.h) must already
# exist before configuring: build.sh builds it first, then runs meson. The
# archive is a Linux cgo c-archive that statically links the Go runtime and
# dynamically links ALSA (via ebitengine/oto), so the final link needs
# -lasound -lpthread -ldl -lm AFTER the archive (left-to-right resolution).

project('opendeezer-gnome', 'c',
  version: '4.1.0',
  meson_version: '>=0.59.0',
  default_options: ['c_std=c11', 'warning_level=1'])

# Localization (GNU gettext). GETTEXT_PACKAGE names the message catalog
# (opendeezer-gnome.mo); LOCALEDIR is where the installed .mo files live and is
# passed to bindtextdomain() in opendeezer_run(). The i18n module drives the
# po/ subdir (catalog compile/install) and the .desktop translation merge.
i18n = import('i18n')
add_project_arguments(
  '-DGETTEXT_PACKAGE="opendeezer-gnome"',
  '-DLOCALEDIR="@0@"'.format(get_option('prefix') / get_option('localedir')),
  language: 'c')

deps = [
  # gtk_picture_set_content_fit is 4.8+; CSS string loader guarded for 4.12.
  dependency('gtk4', version: '>=4.10'),
  # AdwNavigationSplitView/AdwToolbarView are 1.4; AdwAboutDialog/AdwSwitchRow
  # are 1.5; AdwPreferencesDialog is 1.5 (older falls back to the window).
  dependency('libadwaita-1', version: '>=1.5'),
  dependency('json-glib-1.0'),
  # GDBus (MPRIS) ships in gio; pulled in transitively by gtk4 but make explicit.
  dependency('gio-2.0'),
  # Embedded Deezer login: the GTK4 WebKit port (header webkit/webkit.h).
  dependency('webkitgtk-6.0'),
  # The arl cookie is read back as a SoupCookie from the WebKit cookie manager
  # (libsoup-3.0 is pulled in by webkitgtk-6.0; declared here for its symbols).
  dependency('libsoup-3.0'),
]

# Translations: builds + installs the per-locale message catalogs from po/.
subdir('po')

# Embedded resources (app icon) compiled into the binary.
gnome = import('gnome')
resources = gnome.compile_resources('opendeezer-resources',
  'data/opendeezer.gresource.xml', source_dir: 'data')

# Prebuilt Go engine archive + its generated header.
core_archive = meson.current_source_dir() / 'lib' / 'libdeezercore.a'
dzcore = declare_dependency(
  link_args: [core_archive, '-lasound', '-lpthread', '-ldl', '-lm'],
  include_directories: include_directories('lib'),
)

executable('opendeezer-gnome',
  'src/main.c', 'src/details.c', 'src/explore.c', 'src/home.c', 'src/recent.c', 'src/rowmarks.c', 'src/standalone.c', resources,
  dependencies: deps + [dzcore],
  install: true)

# GTK backend for the unified Linux client (gui/linux launcher dlopen's this).
shared_library('opendeezer-gtk',
  'src/main.c', 'src/details.c', 'src/explore.c', 'src/home.c', 'src/recent.c', 'src/rowmarks.c', resources,
  dependencies: deps + [dzcore],
  install: true)

# Desktop entry: translations (Name/GenericName/Comment/Keywords) are merged in
# from po/ by msgfmt --desktop. The installed filename stays byte-for-byte the
# same (org.opendeezer.OpenDeezer.desktop) so nothing that references it breaks.
i18n.merge_file(
  input: 'data/org.opendeezer.OpenDeezer.desktop.in',
  output: 'org.opendeezer.OpenDeezer.desktop',
  type: 'desktop',
  po_dir: 'po',
  install: true,
  install_dir: get_option('datadir') / 'applications')

# App icon (matches the .desktop Icon= name so the shell + window pick it up).
install_data('data/opendeezer.png',
  install_dir: get_option('datadir') / 'icons/hicolor/512x512/apps',
  rename: 'org.opendeezer.OpenDeezer.png')
