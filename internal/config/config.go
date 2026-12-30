// Package config centralizes OpenDeezer's user configuration (env vars +
// ~/.config/opendeezer files) for the bits shared between the TUI and the GUI
// engine (corelib): the control API and Discord Rich Presence settings.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"
)

var (
	baseDirMu       sync.RWMutex
	baseDirOverride string
)

// SetBaseDir overrides the directory Dir returns. Hosts whose platform
// os.UserConfigDir is not a writable, persistent path — Android and iOS, where
// it resolves outside the app sandbox — must call this once at startup with an
// app-private directory, otherwise settings (media.json, tokens) and on-disk
// caches can't be saved or don't survive a relaunch. "" restores the default.
func SetBaseDir(dir string) {
	baseDirMu.Lock()
	baseDirOverride = strings.TrimSpace(dir)
	baseDirMu.Unlock()
}

// Dir is ~/.config/opendeezer (platform UserConfigDir + "opendeezer").
func Dir() (string, error) {
	baseDirMu.RLock()
	override := baseDirOverride
	baseDirMu.RUnlock()
	if override != "" {
		return override, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "opendeezer"), nil
}

// ReadFile returns the trimmed contents of a small settings file, "" if there is
// none. It is for the settings a client keeps for itself.
func ReadFile(name string) string { return readFile(name) }

func readFile(name string) string {
	// Primary: the platform config dir (macOS: ~/Library/Application Support).
	if dir, err := Dir(); err == nil {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	// Fallback: ~/.config/opendeezer (Linux-style), so a file placed there still
	// works on macOS where UserConfigDir differs.
	if home, err := os.UserHomeDir(); err == nil {
		if b, err := os.ReadFile(filepath.Join(home, ".config", "opendeezer", name)); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

// Control holds the control-API settings (remote control + MCP).
type Control struct {
	Enabled     bool
	Addr        string // host:port; "" -> 127.0.0.1:7654
	Token       string // bearer token ("" = no auth, localhost only)
	SameAccount bool   // require a matching Deezer account when no token (LAN)

	// RequirePairing refuses the bare account id from other machines: they must
	// send the token or pair with a code. Off by default.
	RequirePairing bool
}

// LoadControl reads the control-API config from $OPENDEEZER_CONTROL ("1"/addr) +
// $OPENDEEZER_CONTROL_TOKEN, else ~/.config/opendeezer/{control.txt,control-token.txt}.
func LoadControl() Control {
	c := Control{Addr: "127.0.0.1:7654"}
	v := strings.TrimSpace(os.Getenv("OPENDEEZER_CONTROL"))
	if v == "" {
		v = readFile("control.txt")
	}
	switch {
	case v == "":
		// Control isn't explicitly enabled — leave Enabled=false, but still fall
		// through to read a configured token below. Callers that always start a
		// LAN server regardless of this flag (the phone remote / Connect host via
		// mobileStartServer) must honor a configured token; returning here would
		// hand them an empty token and silently downgrade them to same-account
		// auth (B9). Enable-gated callers (desktop startServices, corelib) still
		// key off c.Enabled, so this only populates a field they'd otherwise skip.
	case v == "1" || strings.EqualFold(v, "on") || strings.EqualFold(v, "true"):
		c.Enabled = true
	case v == "0" || strings.EqualFold(v, "off") || strings.EqualFold(v, "false") || strings.EqualFold(v, "no"):
		c.Enabled = false
	default:
		c.Enabled = true
		c.Addr = v // an explicit host:port
	}
	c.Token = strings.TrimSpace(os.Getenv("OPENDEEZER_CONTROL_TOKEN"))
	if c.Token == "" {
		c.Token = readFile("control-token.txt")
	}
	// LAN bind + no token => default to same-account auth.
	if c.Enabled && c.Token == "" && !isLoopbackAddr(c.Addr) {
		c.SameAccount = true
	}
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_CONTROL_SAMEACCOUNT")); v != "" {
		c.SameAccount = isOn(v)
	}
	v = strings.TrimSpace(os.Getenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING"))
	if v == "" {
		v = readFile(requirePairingFile)
	}
	c.RequirePairing = isOn(v)
	return c
}

const requirePairingFile = "control-require-pairing.txt"

const (
	autoplayFile        = "autoplay.txt"
	autoplayOfferedFile = "autoplay-offered.txt"
)

// LoadAutoplay reads the shared autoplay preference. A missing file is off,
// and a missing offered file means the question has not been asked. Every
// client reads this instead of keeping a second copy.
func LoadAutoplay() (enabled, offered bool) {
	return isOn(readFile(autoplayFile)), readFile(autoplayOfferedFile) != ""
}

// SaveAutoplay stores the switch and marks the question answered, so it is
// not asked again after the listener used the setting.
func SaveAutoplay(enabled bool) error {
	v := "0"
	if enabled {
		v = "1"
	}
	if err := writeFile(autoplayFile, v); err != nil {
		return err
	}
	return writeFile(autoplayOfferedFile, "1")
}

// MarkAutoplayOffered records that the question was declined. The switch
// stays off.
func MarkAutoplayOffered() error {
	return writeFile(autoplayOfferedFile, "1")
}

func isOn(v string) bool {
	return v == "1" || strings.EqualFold(v, "on") || strings.EqualFold(v, "true")
}

// SaveRequirePairing persists Control.RequirePairing.
func SaveRequirePairing(on bool) error {
	if on {
		return writeFile(requirePairingFile, "1")
	}
	return writeFile(requirePairingFile, "")
}

// writeFile writes contents to a file under Dir(), creating the directory if
// needed. Unlike readFile it only ever targets the primary (platform) config
// dir — there's exactly one place a setting should be written to.
func writeFile(name, contents string) error {
	return writePrepared(name, contents, protectListeningFile)
}

func writePrepared(name, contents string, protect func(string) error) error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Write atomically (temp file + rename) so a crash or a concurrent reader in
	// another client never sees a truncated/torn file — an emptied
	// control-token.txt would silently downgrade the LAN control API from bearer
	// auth to same-account auth.
	// Android backup rules match exact paths, not a random suffix left by
	// a killed writer. Stage sharing files in an excluded sibling directory.
	stage := dir
	switch name {
	case lastfmFile, "lastfm-session.json", "lastfm-queue.json", listenBrainzFile, "listenbrainz-queue.json", "listening.json":
		stage = filepath.Join(dir, sharingStage)
		if err := os.MkdirAll(stage, 0700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(stage, name+".tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // no-op after a successful rename
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	// A rename replaces the previous file's backup metadata as well as
	// its contents. Protect the new inode before writing even one byte.
	if stage != dir {
		if err := protect(tmpName); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if _, err := tmp.WriteString(contents); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(dir, name))
}

// SaveControlEnabled persists whether the control API starts automatically, so
// a Settings UI can flip it without editing env vars or config files by hand.
// addr is the bind address to remember while enabled (typically the current
// LoadControl().Addr); pass "" to disable.
func SaveControlEnabled(enabled bool, addr string) error {
	v := ""
	if enabled {
		v = strings.TrimSpace(addr)
	}
	return writeFile("control.txt", v)
}

// SaveControlToken persists the control-API bearer token. "" clears it, which
// falls back to same-account auth on a LAN bind.
func SaveControlToken(token string) error {
	return writeFile("control-token.txt", strings.TrimSpace(token))
}

// IsLoopbackAddr reports whether a host:port binds only the loopback interface.
func IsLoopbackAddr(addr string) bool { return isLoopbackAddr(addr) }

// isLoopbackAddr reports whether a host:port binds only the loopback interface.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	switch host {
	case "", "0.0.0.0", "::":
		return false // wildcard = all interfaces
	case "localhost":
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// LoadPeers returns manually-configured Connect peer addresses (host[:port]),
// from $OPENDEEZER_CONNECT_PEERS (comma-separated) and
// ~/.config/opendeezer/connect-peers.txt (one per line). These are merged into
// the device picker alongside LAN discovery, so Connect works over networks that
// carry no multicast/broadcast (e.g. Tailscale/VPN — unicast-only meshes).
func LoadPeers() []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !strings.HasPrefix(s, "#") && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, p := range strings.Split(os.Getenv("OPENDEEZER_CONNECT_PEERS"), ",") {
		add(p)
	}
	for _, line := range strings.Split(readFile("connect-peers.txt"), "\n") {
		add(line)
	}
	return out
}

// PeerHostPorts returns the configured Connect peers (LoadPeers) normalized to
// host:port form, for passing to discovery.Discover as unicast probe targets so
// static peers answer even on multicast-filtered networks.
func PeerHostPorts() []string {
	var out []string
	for _, p := range LoadPeers() {
		if e, err := endpoint.Parse(p); err == nil && e.Scheme == "http" {
			out = append(out, e.Authority())
		}
	}
	return out
}

// NormalizePeer returns the canonical origin and a picker address. HTTPS
// addresses retain their scheme even when passed through a string-only bridge.
func NormalizePeer(addr string) (base, address string) {
	e, err := endpoint.Parse(addr)
	if err != nil {
		return "", ""
	}
	return e.Origin(), e.Address()
}

// EQ is the persisted equalizer + mono-downmix state. It is loaded and saved by
// the audio engine itself (not per client), so the TUI, every GUI and the
// control API all share one set of settings through ~/.config/opendeezer.
type EQ struct {
	Enabled  bool      `json:"enabled"`
	Mono     bool      `json:"mono"`
	PreampDB float64   `json:"preampDb"`
	GainsDB  []float64 `json:"gainsDb"`
	Preset   string    `json:"preset"`
}

// LoadEQ reads eq.json from the config dir. ok is false when the file is
// missing or unparseable (caller falls back to defaults).
func LoadEQ() (eq EQ, ok bool) {
	s := readFile("eq.json")
	if s == "" {
		return EQ{}, false
	}
	if err := json.Unmarshal([]byte(s), &eq); err != nil {
		return EQ{}, false
	}
	return eq, true
}

// SaveEQ persists the equalizer state to eq.json in the config dir.
func SaveEQ(eq EQ) error {
	b, err := json.Marshal(eq)
	if err != nil {
		return err
	}
	return writeFile("eq.json", string(b))
}

// Media is the persisted media/streaming configuration (media.json in the
// config dir), shared across every client like EQ. Its zero value is the
// default behavior: no on-disk stream cache.
type Media struct {
	// MediaCacheMB is the on-disk raw-stream cache budget in megabytes
	// (see internal/mediacache). 0 — the default — disables the cache
	// entirely; negative values are clamped to 0.
	MediaCacheMB int `json:"mediaCacheMB"`
}

// LoadMedia reads media.json from the config dir. A missing or unparseable
// file yields the zero value (cache disabled). Negative cache sizes are
// clamped to 0.
func LoadMedia() Media {
	var m Media
	if s := readFile("media.json"); s != "" {
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			m = Media{}
		}
	}
	if m.MediaCacheMB < 0 {
		m.MediaCacheMB = 0
	}
	return m
}

// SaveMedia persists the media settings to media.json in the config dir,
// clamping a negative cache size to 0 (disabled) first. The JSON is indented so
// the file stays easy to edit by hand.
func SaveMedia(m Media) error {
	if m.MediaCacheMB < 0 {
		m.MediaCacheMB = 0
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFile("media.json", string(b)+"\n")
}

// EnsureMedia is LoadMedia for startup: when no media.json exists yet it first
// writes one holding the defaults, so the stream-cache setting can be found and
// edited from the first launch instead of having to be created by hand. An
// existing file — even one that doesn't parse — is never overwritten, and a
// failed write is ignored (the defaults still apply).
func EnsureMedia() Media {
	if !configFileExists("media.json") {
		_ = SaveMedia(Media{})
	}
	return LoadMedia()
}

// configFileExists reports whether name is present in either place readFile
// looks (the platform config dir, then ~/.config/opendeezer), so a default is
// never written over — or in front of — a file the user already has. A path
// that can't be checked counts as present.
func configFileExists(name string) bool {
	var paths []string
	if dir, err := Dir(); err == nil {
		paths = append(paths, filepath.Join(dir, name))
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".config", "opendeezer", name))
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil || !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// LoadVolume returns the persisted playback volume (0..1) from volume.txt in
// the config dir. ok is false when none is saved or the value can't be read, and
// the caller keeps its default (full volume). Like EQ, the audio engine loads
// and saves it itself, so every client shares one level.
func LoadVolume() (v float64, ok bool) {
	s := readFile("volume.txt")
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return clampVolume(v), true
}

// SaveVolume persists the playback volume, clamped to 0..1 and rounded to
// 0.001 so the file holds a plain value like 0.35.
func SaveVolume(v float64) error {
	if math.IsNaN(v) {
		return errors.New("config: volume is NaN")
	}
	v = math.Round(clampVolume(v)*1000) / 1000
	return writeFile("volume.txt", strconv.FormatFloat(v, 'f', -1, 64))
}

func clampVolume(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// LoadEpisodeSpeed returns the speed podcast episodes are played at, and false when none
// is saved. The player checks its range.
func LoadEpisodeSpeed() (v float64, ok bool) {
	v, err := strconv.ParseFloat(readFile("episode-speed.txt"), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// SaveEpisodeSpeed persists the speed of podcast episodes.
func SaveEpisodeSpeed(v float64) error {
	return writeFile("episode-speed.txt", strconv.FormatFloat(v, 'f', -1, 64))
}

// LoadDiscordAppID returns the Discord application id for Rich Presence, from
// $OPENDEEZER_DISCORD_APP_ID or ~/.config/opendeezer/discord-app-id.txt. Empty
// disables the feature.
func LoadDiscordAppID() string {
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_DISCORD_APP_ID")); v != "" {
		return v
	}
	return readFile("discord-app-id.txt")
}

// LoadLanguage returns the persisted UI language code (e.g. "fr", "zh"), from
// $OPENDEEZER_LANG or ~/.config/opendeezer/language.txt. An empty result means
// "auto" — the caller should fall back to locale detection. Shared across every
// client so the language chosen in one place (TUI, GUI) applies everywhere.
func LoadLanguage() string {
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_LANG")); v != "" {
		return v
	}
	return readFile("language.txt")
}

// LanguageSetting returns ONLY the persisted language file (~/.config/opendeezer/
// language.txt), ignoring $OPENDEEZER_LANG. LoadLanguage lets the env var win so a
// forced locale applies everywhere at startup; the in-app Language menu, however,
// edits and displays its own persisted selection, so it must read the file alone —
// otherwise a set OPENDEEZER_LANG would freeze the menu on one entry and desync its
// label from the locale actually applied.
func LanguageSetting() string {
	return readFile("language.txt")
}

// SaveLanguage persists the UI language code. "" clears it (back to auto).
func SaveLanguage(code string) error {
	return writeFile("language.txt", strings.TrimSpace(code))
}

// DefaultDownloadDir is where downloaded tracks land when the user hasn't chosen
// a folder: <home>/Music/OpenDeezer, falling back to <home>/Downloads/OpenDeezer
// and finally "OpenDeezer" in the working directory. Shared across every client
// so the default is identical everywhere.
func DefaultDownloadDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		music := filepath.Join(home, "Music")
		if fi, err := os.Stat(music); err == nil && fi.IsDir() {
			return filepath.Join(music, "OpenDeezer")
		}
		return filepath.Join(home, "Downloads", "OpenDeezer")
	}
	return "OpenDeezer"
}

// LoadDownloadDir returns the folder downloaded tracks are saved to, from
// $OPENDEEZER_DOWNLOAD_DIR, then ~/.config/opendeezer/download-dir.txt, then
// [DefaultDownloadDir]. Shared by the TUI and every GUI so a folder chosen in
// one client applies everywhere. A value that can't name a local folder (a
// content:// URI an older Android build stored, for one) is ignored in favour
// of the next source, so downloads never fail on a stale setting.
func LoadDownloadDir() string {
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_DOWNLOAD_DIR")); v != "" {
		// A relative path in the environment means the shell's working dir.
		if p, ok := localDir(v, ""); ok {
			return p
		}
	}
	if v := readFile("download-dir.txt"); v != "" {
		if p, ok := localDir(v, homeDir()); ok {
			return p
		}
	}
	return DefaultDownloadDir()
}

// SaveDownloadDir persists the download folder. "" clears it (back to the
// default). "~" expands to the home folder and a relative path is taken from
// the home folder (so "Music/Deezer" means ~/Music/Deezer, not a folder next
// to wherever the app was started). A URI such as Android's content:// is
// rejected with ErrNotLocalDir, leaving the current setting untouched.
func SaveDownloadDir(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return writeFile("download-dir.txt", "")
	}
	p, ok := localDir(path, homeDir())
	if !ok {
		return ErrNotLocalDir
	}
	return writeFile("download-dir.txt", p)
}

// ErrNotLocalDir is returned by SaveDownloadDir for a value that can't name a
// folder on this machine, such as a URI.
var ErrNotLocalDir = errors.New("the download folder must be a folder path on this device")

// ResolveDownloadDir interprets an explicit command-line folder with the
// same home expansion and working directory as the environment override.
// The shell has already parsed the argument. Spaces belong to the folder name.
func ResolveDownloadDir(path string) (string, bool) {
	if strings.ContainsRune(path, 0) {
		return "", false
	}
	return localDir(path, "")
}

// localDir turns a folder typed by the user into an absolute local path: "~"
// and "~/..." expand to the home folder, and a relative path is resolved
// against base (or the working directory when base is ""). It reports false for
// anything that can't name a local folder: a URI (content://, file://, ...) or
// a "~" with no known home folder.
func localDir(p, base string) (string, bool) {
	if p == "" || strings.Contains(p, "://") {
		return "", false
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home := homeDir()
		if home == "" {
			return "", false
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		if base != "" {
			p = filepath.Join(base, p)
		} else if abs, err := filepath.Abs(p); err == nil {
			p = abs
		} else {
			return "", false
		}
	}
	return filepath.Clean(p), true
}

// homeDir is the user's home folder, or "" when it is unknown.
func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// LoadAdsDisabled reports whether the user has opted out of Deezer Free's
// play-reporting/ads, from $OPENDEEZER_DISABLE_ADS or
// ~/.config/opendeezer/ads-disabled.txt. Default false (ads/reporting on). This
// only affects free accounts; it is the user's explicit, at-own-risk choice
// (see deezer.SetAdsDisabled for the tradeoff). Shared across every client.
func LoadAdsDisabled() bool {
	v := strings.TrimSpace(os.Getenv("OPENDEEZER_DISABLE_ADS"))
	if v == "" {
		v = readFile("ads-disabled.txt")
	}
	return v == "1" || strings.EqualFold(v, "on") || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}

// LoadProfileID returns the Deezer Family profile (USER_ID) to switch to after
// login, from ~/.config/opendeezer/profile.txt. Empty means "the account's
// default profile". Shared across every client.
func LoadProfileID() string {
	return readFile("profile.txt")
}

// SaveProfileID persists the selected Family profile. "" clears it.
func SaveProfileID(id string) error {
	return writeFile("profile.txt", strings.TrimSpace(id))
}

// SaveAdsDisabled persists the free-tier ads opt-out.
func SaveAdsDisabled(disabled bool) error {
	v := "0"
	if disabled {
		v = "1"
	}
	return writeFile("ads-disabled.txt", v)
}
