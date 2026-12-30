#include "mainwindow.h"
#include "ask.h"
#include "details.h"
#include "flowpage.h"
#include "historyperiod.h"
#include "layout.h"
#include "recommendations.h"
#include "offlineshelf.h"
#include "downloads.h"
#include "logindialog.h"
#include "mpris.h"
#include "settingsdialog.h"
#include "theme.h"

#include <QAction>
#include <QAbstractItemView>
#include <QApplication>
#include <QBrush>
#include <QCheckBox>
#include <QClipboard>
#include <QCloseEvent>
#include <QColor>
#include <QCoreApplication>
#include <QDesktopServices>
#include <QDialog>
#include <QDialogButtonBox>
#include <QSpinBox>
#include <atomic>
#include <memory>
#include <QDir>
#include <QDockWidget>
#include <QFile>
#include <QFileInfo>
#include <QFont>
#include <QFrame>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QIcon>
#include <QImage>
#include <QInputDialog>
#include <QComboBox>
#include <QFormLayout>
#include <QFutureWatcher>
#include <QPersistentModelIndex>
#include <QPlainTextEdit>
#include <QScopedValueRollback>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QKeySequence>
#include <QLabel>
#include <QLineEdit>
#include <QListView>
#include <QListWidget>
#include <QActionGroup>
#include <QLocale>
#include <QMenu>
#include <QMenuBar>
#include <QMessageBox>
#include <QPainter>
#include <QPalette>
#include <QPixmap>
#include <QProxyStyle>
#include <QPushButton>
#include <QRandomGenerator>
#include <QScrollArea>
#include <QSignalBlocker>
#include <QSlider>
#include <QSplitter>
#include <QStackedWidget>
#include <QStatusBar>
#include <QStringList>
#include <QStyle>
#include <QSystemTrayIcon>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QTime>
#include <QTimer>
#include <QToolButton>
#include <QUrl>
#include <QVBoxLayout>
#include <QtConcurrent>

#include <utility> // std::exchange

// The Go engine's C API. Built by build.sh into lib/libdeezercore.{a,h}.
extern "C" {
#include "libdeezercore.h"
}

// Audio-quality controls. Declared here as well so the GUI still compiles
// against an older generated header; identical redeclarations are harmless.
extern "C" void DZSetQuality(int level); // 0=MP3_128, 1=MP3_320, 2=FLAC
extern "C" char *DZFormat(void);         // human label of the current stream
extern "C" int  DZHighQuality(void);

// v0.3 additions. Redeclared here (like the quality controls above) so the GUI
// still builds against an older generated header; identical redeclarations are
// harmless. All *JSON results are malloc'd C strings — free them with DZFree.
extern "C" char *DZAccountJSON(void);           // {userId,name,offer,canHq,canHifi,premium,loggedIn}
extern "C" char *DZChartsJSON(void);            // {tracks,albums,artists,playlists}
extern "C" char *DZArtistTopJSON(char *id);     // {tracks}
extern "C" char *DZArtistProfileJSON(char *id); // {artist,top,albums,related}
extern "C" char *DZLyricsJSON(char *trackID);   // {plain,synced:[{timeMs,text}],isSynced}
extern "C" void  DZSetReplayGain(int on);       // 1=on, 0=off
extern "C" int   DZReplayGain(void);            // 1=on, 0=off

// v0.4 additions. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclarations are
// harmless. *JSON results are malloc'd C strings — free with DZFree. Mutations
// return int (1 = ok, 0 = fail).
extern "C" char *DZFlowJSON(void);                         // {tracks:[...]}
extern "C" char *DZSearchPodcastsJSON(char *q);            // {podcasts:[...]}
extern "C" char *DZPodcastEpisodesJSON(char *podcastID);   // {episodes:[...]}
extern "C" int   DZPlayEpisode(char *episodeID, long long durationMs);
extern "C" char *DZAudioDevicesJSON(void);                 // {devices:[{id,name,isDefault}]}
extern "C" int   DZSetAudioDevice(char *id);               // "" = system default
extern "C" char *DZCurrentAudioDevice(void);               // malloc'd; free with DZFree
extern "C" void  DZSetGapless(int on);
extern "C" int   DZGapless(void);
extern "C" void  DZSetCrossfadeMS(int ms);
extern "C" int   DZCrossfadeMS(void);
extern "C" double DZEpisodeSpeed(void);
extern "C" void  DZSetEpisodeSpeed(double speed);
extern "C" void  DZPreload(char *trackID, long long durationMs);

// DZDownloadDir returns the configured download folder (malloc'd — free with DZFree);
// DZSetDownloadDir sets it (1 = ok, 0 = fail). DZIsPreview reports whether the
// engine is currently streaming a 30-second preview (1 = yes, 0 = no).
extern "C" char *DZDownloadDir(void);
extern "C" int   DZSetDownloadDir(char *path);
extern "C" int   DZIsPreview(void);

// OpenDeezer Connect (LAN device transfer). Redeclared here (like the blocks
// above) so the GUI still builds against an older generated header; identical
// redeclarations are harmless. char* results are malloc'd — free with DZFree.
extern "C" int DZNewDeviceScan();
extern "C" void DZCancelDeviceScan(int id);
extern "C" char *DZRunDeviceScan(int id, int timeoutMS); // JSON [{name,addr,client,version}]
extern "C" int   DZConnectDevice(char *addr);      // 1 ok, 0 fail; addr = host:port
extern "C" void  DZDisconnectDevice(void);         // return playback to this computer
extern "C" char *DZConnectedDevice(void);          // host:port ("" if local)
extern "C" void  DZSetClientInfo(char *client, char *device); // call BEFORE DZInit
// The track ACTUALLY playing, as the usual track JSON shape
// ({id,name,artistLine,albumName,artworkUrl,artistId,durationMs,explicit}); "{}"
// when nothing plays. Reflects tracks started on this device AND, when routed via
// OpenDeezer Connect, the remote device's current track. Free with DZFree.
extern "C" char *DZNowPlayingJSON(void);

// v1.0 additions. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclarations are harmless.
// Both forward to the connected remote via the control API when routed.
extern "C" void DZSetRepeat(int mode);   // 0=off, 1=all, 2=one
extern "C" void DZSetShuffle(int on);    // 1=on, 0=off

// Home aggregator. Returns {"topTracks":[jTrack],"topAlbums":[jAlbum],
// "playlists":[jPlaylist]}; best-effort (empty sections when no data).
// Redeclared here (like the blocks above) so the GUI still builds against an
// older generated header; identical redeclarations are harmless.
extern "C" char *DZHomeJSON(void);

// Phone Web Remote. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclarations are harmless.
// DZWebRemoteQRPNG returns raw PNG bytes — free with DZFreeBytes; NULL/0 when off.
extern "C" void           DZWebRemoteSetEnabled(int on);    // 1=enable (start LAN server), 0=disable
extern "C" char          *DZWebRemoteInfoJSON(void);        // {"enabled":bool,"code":"...","url":"...","port":N}
extern "C" unsigned char *DZWebRemoteQRPNG(int *outLen);    // PNG blob encoding the URL; free with DZFreeBytes

// v1.5.1 addition. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclaration is
// harmless. Checks GitHub for a newer release; never downloads/installs
// anything. Result is a malloc'd JSON string — free with DZFree.
extern "C" char *DZCheckUpdateJSON(void); // {"current","latest","hasUpdate","url","notes"}

// No-Internet detection. Redeclared here (like the blocks above) so the GUI
// still builds against an older generated header; identical redeclaration is
// harmless. Returns why the most recent DZInit failed, so the UI can show a
// No-Internet retry screen instead of pushing the user to re-authenticate:
// 0 = ok / logged in, 1 = ARL expired or invalid, 2 = no internet, 3 = other.
extern "C" int DZLoginErrorKind(void);

// v2.2.0 additions. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclarations are
// harmless. *JSON results are malloc'd C strings — free with DZFree.
//   DZTrackMixJSON / DZArtistMixJSON: "Start radio" mixes — {"tracks":[...]},
//     the same wire shape as a Flow page, so the track parser is
//     reused. Seeded from a track / an artist respectively.
//   DZHistoryRecentJSON(n): the newest n local listening-history entries as a
//     JSON array [{trackId,title,artist,album,startedAt,durationPlayedSec}]
//     (newest first; n<=0 = all; "[]" when unavailable).
//   DZHistoryStatsJSON(sinceDays): {"topTracks":[{trackId,title,artist,plays,
//     totalSec}],"topArtists":[{artist,plays,totalSec}],"totalSeconds":N}.
//   DZQueueSet(js): replace the engine-side queue with the GUI's (js = JSON
//     array in the shared wire shape); 1 = ok, 0 = parse error. Once its cursor
//     is aligned (DZQueueSetIndex) the engine owns natural-finish auto-advance.
//   DZQueueSetIndex(i): align the engine queue cursor with the playing row.
//   DZQueueIndex(): the engine queue cursor (-1 when empty/unsynced) — polled in
//     tick() to follow an engine-driven advance once the queue is synced.
extern "C" char *DZTrackMixJSON(char *id);
extern "C" char *DZArtistMixJSON(char *id);
extern "C" char *DZHistoryRecentJSON(int n);
extern "C" char *DZHistoryStatsJSON(int sinceDays);
extern "C" int   DZQueueSet(char *js);
extern "C" void  DZQueueSetIndex(int i);
extern "C" int   DZQueueIndex(void);
extern "C" int   DZAutoplay(void);
extern "C" void  DZSetAutoplay(int on);
extern "C" int   DZAutoplayOffered(void);
extern "C" char *DZAutoplayOffer(void);
extern "C" void  DZAnswerAutoplay(int yes);
extern "C" int   DZAutoplayMissCount(void);
extern "C" int   DZSleepTimerEndOfTrack(void);

// Deezer links. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclarations are
// harmless. DZResolveLinkJSON and DZShareURL are malloc'd — free with DZFree.
// DZLooksLikeLink is 1 for one Deezer link and 0 for a search. This app does
// not register as a handler for these links.
extern "C" int   DZLooksLikeLink(char *raw);
extern "C" char *DZResolveLinkJSON(char *raw);
extern "C" char *DZShareURL(char *kind, char *id);

// v3.0.0 additions. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclarations are
// harmless. All three read the routed remote's state when casting, so a casting
// host GUI reflects the real state.
//   DZGetRepeat: current repeat mode as "off" / "all" / "one" — malloc'd C
//     string, free with DZFree.
//   DZGetShuffle: 1 when shuffle is on, else 0.
//   DZFavoriteIDsJSON: the account's liked-track ids as a JSON array of strings
//     (e.g. ["123","456"]; "[]" when none) — malloc'd, free with DZFree. Backs
//     truthful heart state without shipping every track's full metadata.
extern "C" char *DZGetRepeat(void);       // "off" | "all" | "one"
extern "C" int   DZGetShuffle(void);      // 1 = on, 0 = off
extern "C" char *DZFavoriteIDsJSON(void); // ["<trackId>", ...]

// v3.0.0 additions — Up-Next queue editor + offline downloads. Redeclared here
// (like the blocks above) so the GUI still builds against an older generated
// header; identical redeclarations are harmless. char* results are malloc'd —
// free with DZFree. DZQueueSet / DZQueueSetIndex / DZQueueIndex are declared in
// the v2.2.0 block above and reused here.
//   DZQueueJSON: the engine queue as {"version":N,"index":I,"tracks":[...]}
//     (tracks in the shared shape DZQueueSet consumes) — backs Up Next & Resume.
//   DZQueueRemove(i): drop the queue entry at index i.
//   DZQueueMove(from,to): relocate the entry at `from` to index `to`.
//   DZQueueInsertNext(js): insert one track (js = a single track JSON object in
//     the shared shape) immediately after the current cursor ("Play next").
//   DZDownloadForOffline(trackID): save a track for offline playback — blocking +
//     premium-only, like DZDownloadTrack. Returns {"key":"<id>","path":"...",
//     "error":""}; the "key" identifies the stored track (feeds the offline mirror).
extern "C" char *DZQueueJSON(void);
extern "C" long long DZQueueVersion(void);
extern "C" int   DZQueueRemove(int i);
extern "C" int   DZQueueMove(int from, int to);
extern "C" int   DZQueueInsertNext(char *js);
extern "C" int   DZQueueAdd(char *id, int next);
extern "C" int   DZQueueJump(int i);
extern "C" char *DZDownloadForOffline(char *trackID);

// v4.0.0 additions — session restore, Family profiles, cache inspection,
// Connect pairing detection and config-dir mode tightening. Redeclared here
// so the GUI still compiles against an older generated header.
extern "C" void  DZTightenConfig(void);
extern "C" int   DZSessionSave(void);
extern "C" char *DZSessionJSON(void);
// For the listener with this DZListenerKey, taken when they asked: 0, and nothing is
// done, when somebody else is logged in by the time a worker calls.
extern "C" int   DZSessionResumeFor(char *listener);
extern "C" int   DZSessionClearFor(char *listener);
extern "C" char *DZProfilesJSON(void);
extern "C" int   DZSwitchProfile(char *userID);
extern "C" char *DZCacheJSON(void);
extern "C" int   DZCacheRemove(char *trackID);
extern "C" int   DZCacheClear(void);
extern "C" int   DZConnectNeedsPairing(void);

// v4.1 addition — collaborative playlists. Redeclared here so the GUI still
// compiles against an older generated header.
extern "C" char *DZPlaylistInfoJSON(char *id); // {playlist:{...,ownerId,collaborative,canEdit}}

// v4.1 additions. Redeclared here (like the blocks above) so the GUI still
// builds against an older generated header; identical redeclarations are
// harmless.
//   DZOfflineMode: 1 while the engine runs without a Deezer session because the
//     launch login found no network. DZPlay and the engine queue then play the
//     tracks DZCacheJSON lists and refuse every other one.
//   DZPairDevice(addr, code): trade the 6-digit code shown on the device at addr
//     (host:port) for a session kept for later DZConnectDevice calls. 1 = paired.
//     Blocking (network). It only says yes or no, never why.
extern "C" int   DZOfflineMode(void);
extern "C" char *DZOfflineListenerKey(void);
extern "C" int   DZPairDevice(char *addr, char *code);
// Tailscale: Connect can list the players of the user's tailnet instead of searching this
// network. DZTailnetStatusJSON says which; free with DZFree. DZConnectedOwnMusic is 1 while
// the connected device plays its own queue and takes no songs from here, as those players
// do. DZDeviceNext and DZDevicePrev move it through that queue; they block.
extern "C" char *DZTailnetStatusJSON(void);
extern "C" int   DZConnectedOwnMusic(void);
extern "C" void  DZDeviceNext(void);
extern "C" void  DZDevicePrev(void);
// Moves when a track becomes playable offline, is evicted or removed, or the
// cache is switched on or off. Cheap; tick() reloads DZCacheJSON only then.
extern "C" long long DZCacheVersion(void);

namespace {

// A slider style that makes a left-click on the groove jump straight to that
// position (absolute set), instead of paging one step toward it. Applied to the
// seek slider so a click seeks directly to the clicked point (drag still works,
// driven by the existing sliderPressed/Released handlers).
class DirectJumpSliderStyle : public QProxyStyle {
public:
    using QProxyStyle::QProxyStyle;
    int styleHint(StyleHint hint, const QStyleOption *opt, const QWidget *w,
                  QStyleHintReturn *ret) const override {
        if (hint == SH_Slider_AbsoluteSetButtons)
            return Qt::LeftButton;
        return QProxyStyle::styleHint(hint, opt, w, ret);
    }
};

// --- small helpers ---------------------------------------------------------

// Pass a QByteArray's bytes to a non-const char* C parameter. The DZ* calls
// copy the string into Go memory during the call, so the QByteArray must simply
// outlive the call (it does — it is a named local in every caller).
char *cstr(const QByteArray &b) { return const_cast<char *>(b.constData()); }

// Take ownership of a malloc'd C string from a DZ*JSON call, copy it into a
// QByteArray and release the C buffer with DZFree.
QByteArray takeJson(char *s) {
    QByteArray b;
    if (s) {
        b = QByteArray(s);
        DZFree(s);
    }
    return b;
}

// For a worker that starts something: with a full thread pool its turn may only come
// once somebody else is listening. owner is empty offline, where there is nobody to
// mix up.
bool stillFor(const QByteArray &owner) {
    return owner.isEmpty() || takeJson(DZListenerKey()) == owner;
}

// Upper end of the seek slider, which counts in seconds.
int seekSeconds(qint64 ms) { return static_cast<int>(qMax<qint64>(1, ms / 1000)); }

QString timeText(qint64 ms) {
    const qint64 s = qMax<qint64>(0, ms) / 1000;
    return QString::asprintf("%lld:%02lld", s / 60, s % 60);
}

QPixmap placeholderPix(int size) { return theme::artPlaceholder(size); }
QIcon placeholderIcon() { return QIcon(placeholderPix(40)); }

Track parseTrack(const QJsonObject &o) {
    Track t;
    t.id         = o.value("id").toString();
    t.name       = o.value("name").toString();
    t.durationMs = static_cast<qint64>(o.value("durationMs").toDouble());
    t.artistLine = o.value("artistLine").toString();
    t.albumName  = o.value("albumName").toString();
    t.artworkUrl = o.value("artworkUrl").toString();
    t.isExplicit = o.value("explicit").toBool();
    t.isEpisode  = o.value("kind").toString() == QLatin1String("episode");
    // First artist's id — used to open the artist view from a track.
    // DZNowPlayingJSON now exposes "artistId" directly (covers both local and
    // remote/Connect tracks); fall back to artists[0].id for full track objects
    // that carry the nested artists array (browse, search, playlist results).
    t.artistId = o.value("artistId").toString();
    if (t.artistId.isEmpty()) {
        const QJsonArray as = o.value("artists").toArray();
        if (!as.isEmpty())
            t.artistId = as.first().toObject().value("id").toString();
    }
    return t;
}

// Highlights the active row of a list: bold as well as colored, so it does not
// depend on color alone.
void markActive(QListWidgetItem *it, bool active) {
    QFont f = it->font();
    f.setBold(active);
    it->setFont(f);
    it->setForeground(active ? QBrush(theme::accentText()) : QBrush());
}

// A small outlined tag of the transport bar. It takes the text color and a
// size relative to the font, so it follows the theme and the text scale.
QLabel *makeBadge(const QString &text) {
    auto *l = new QLabel(text);
    QFont f = l->font();
    f.setPointSizeF(qMax(1.0, f.pointSizeF() * 0.8));
    f.setBold(true);
    l->setFont(f);
    l->setAlignment(Qt::AlignCenter);
    l->setFrameStyle(QFrame::Box | QFrame::Plain);
    l->setContentsMargins(3, 0, 3, 0);
    l->setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed);
    l->setVisible(false);
    return l;
}

// An icon-only button. text is spoken by screen readers and shown as the tooltip,
// and stands in for the icon when the icon theme does not have it.
QToolButton *iconButton(const QIcon &icon, const QString &text) {
    auto *b = new QToolButton;
    b->setIcon(icon);
    if (icon.isNull())
        b->setText(text);
    b->setIconSize(QSize(22, 22));
    b->setAutoRaise(true);
    b->setAccessibleName(text);
    b->setToolTip(text);
    return b;
}

// A row for playback controls or a timeline. Both run left to right in every
// language: their icons are not mirrored, so in a mirrored row "next" would
// point back at the play button.
QWidget *leftToRightRow() {
    auto *w = new QWidget;
    w->setLayoutDirection(Qt::LeftToRight);
    auto *row = new QHBoxLayout(w);
    row->setContentsMargins(0, 0, 0, 0);
    return w;
}

QToolButton *backButton() {
    auto *b = new QToolButton;
    // SP_ArrowBack points the right way in right-to-left languages.
    b->setIcon(b->style()->standardIcon(QStyle::SP_ArrowBack));
    b->setText(QCoreApplication::translate("MainWindow", "Back"));
    b->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    b->setAutoRaise(true);
    return b;
}

// Track title with a leading explicit-content "E" badge (the 🅴 glyph, matching
// the other OpenDeezer front-ends) when the track is flagged explicit.
QString badgedTitle(const Track &t) {
    return t.isExplicit ? QString::fromUtf8("\xF0\x9F\x85\xB4 ") + t.name : t.name;
}
ArtistInfo parseArtistInfo(const QJsonObject &o) {
    ArtistInfo a;
    a.id         = o.value("id").toString();
    a.name       = o.value("name").toString();
    a.artworkUrl = o.value("artworkUrl").toString();
    a.nbFans     = o.value("nbFans").toInt();
    return a;
}
LyricsData parseLyrics(const QByteArray &json) {
    LyricsData d;
    const QJsonObject o = QJsonDocument::fromJson(json).object();
    d.isSynced = o.value("isSynced").toBool();
    d.plain    = o.value("plain").toString();
    for (const QJsonValue &v : o.value("synced").toArray()) {
        const QJsonObject lo = v.toObject();
        LyricsLine ln;
        ln.timeMs = static_cast<qint64>(lo.value("timeMs").toDouble());
        ln.text   = lo.value("text").toString();
        d.lines.push_back(ln);
    }
    return d;
}
Album parseAlbum(const QJsonObject &o) {
    Album a;
    a.id         = o.value("id").toString();
    a.name       = o.value("name").toString();
    a.artworkUrl = o.value("artworkUrl").toString();
    const QJsonArray as = o.value("artists").toArray();
    if (!as.isEmpty())
        a.artistLine = as.first().toObject().value("name").toString();
    return a;
}
Playlist parsePlaylist(const QJsonObject &o) {
    Playlist p;
    p.id         = o.value("id").toString();
    p.name       = o.value("name").toString();
    p.ownerId    = o.value("ownerId").toString();
    p.owner      = o.value("owner").toString();
    p.trackCount = o.value("trackCount").toInt();
    p.artworkUrl = o.value("artworkUrl").toString();
    // Absent unless set: only the library listing and DZPlaylistInfoJSON say.
    p.collaborative = o.value("collaborative").toBool();
    p.canEdit       = o.value("canEdit").toBool();
    return p;
}
Podcast parsePodcast(const QJsonObject &o) {
    Podcast p;
    p.id           = o.value("id").toString();
    p.name         = o.value("name").toString();
    p.description  = o.value("description").toString();
    p.artworkUrl   = o.value("artworkUrl").toString();
    p.episodeCount = o.value("episodeCount").toInt();
    return p;
}
Episode parseEpisode(const QJsonObject &o) {
    Episode e;
    e.id          = o.value("id").toString();
    e.title       = o.value("title").toString();
    e.description = o.value("description").toString();
    e.artworkUrl  = o.value("artworkUrl").toString();
    e.durationMs  = static_cast<qint64>(o.value("durationMs").toDouble());
    e.releaseDate = o.value("releaseDate").toString();
    e.podcastName = o.value("podcastName").toString();
    return e;
}

QVector<Track> parseTracks(const QByteArray &json) {
    QVector<Track> out;
    const QJsonObject obj = QJsonDocument::fromJson(json).object();
    for (const QJsonValue &v : obj.value("tracks").toArray())
        out.push_back(parseTrack(v.toObject()));
    return out;
}

// Blank, unparseable, or an object with a non-empty "error" string. A
// successful empty list is {"tracks":[]} and is not a failure.
bool jsonFailed(const QByteArray &json) {
    const QJsonDocument doc = QJsonDocument::fromJson(json);
    if (!doc.isObject())
        return true;
    return !doc.object().value(QStringLiteral("error")).toString().isEmpty();
}

// Serialize one Track to the shared wire shape consumed by DZQueueSet /
// DZQueueInsertNext (and re-parsed by parseTrack). Kept in one place so the
// whole-queue push and the single-track "Play next" insert always agree.
QJsonObject trackToJsonObj(const Track &t) {
    QJsonObject o;
    o["id"]         = t.id;
    o["name"]       = t.name;
    o["durationMs"] = static_cast<double>(t.durationMs);
    o["artistLine"] = t.artistLine;
    o["artistId"]   = t.artistId;
    o["albumName"]  = t.albumName;
    o["artworkUrl"] = t.artworkUrl;
    o["explicit"]   = t.isExplicit;
    if (!t.artistId.isEmpty() || !t.artistLine.isEmpty()) {
        QJsonObject a;
        a["id"]   = t.artistId;
        a["name"] = t.artistLine;
        o["artists"] = QJsonArray{a};
    }
    return o;
}

// The engine queue as a QVector<Track>: DZQueueJSON returns
// {"version":N,"index":I,"tracks":[...]} (also accepts a bare JSON array).
QVector<Track> parseQueue(const QByteArray &json, int *outIndex = nullptr) {
    QVector<Track> out;
    const QJsonDocument doc = QJsonDocument::fromJson(json);
    QJsonArray arr;
    if (doc.isObject()) {
        const QJsonObject obj = doc.object();
        arr = obj.value("tracks").toArray();
        if (outIndex)
            *outIndex = obj.value("index").toInt(-1);
    } else if (doc.isArray()) {
        arr = doc.array();
    }
    for (const QJsonValue &v : arr)
        out.push_back(parseTrack(v.toObject()));
    return out;
}

// Id sequence of a queue snapshot. A refused edit leaves this unchanged.
static QString trackIdSeq(const QVector<Track> &rows) {
    QString out;
    for (int i = 0; i < rows.size(); ++i) {
        if (i)
            out += QLatin1Char('\n');
        out += rows[i].id;
    }
    return out;
}

// DZProfilesJSON returns a bare JSON array of Family member records
// [{userId,name,pictureUrl,isKid,isAdmin,current}] (or an error object).
QVector<FamilyProfile> parseProfiles(const QByteArray &json) {
    QVector<FamilyProfile> out;
    const QJsonDocument doc = QJsonDocument::fromJson(json);
    if (!doc.isArray())
        return out;
    for (const QJsonValue &v : doc.array()) {
        const QJsonObject o = v.toObject();
        FamilyProfile p;
        p.userId     = o.value("userId").toString();
        p.name       = o.value("name").toString();
        p.pictureUrl = o.value("pictureUrl").toString();
        p.isKid      = o.value("isKid").toBool();
        p.isAdmin    = o.value("isAdmin").toBool();
        p.current    = o.value("current").toBool();
        if (!p.userId.isEmpty())
            out.push_back(p);
    }
    return out;
}

// DZDiscoverDevices returns a JSON array (not an object) of device records.
QVector<ConnectDevice> parseDevices(const QByteArray &json) {
    QVector<ConnectDevice> out;
    for (const QJsonValue &v : QJsonDocument::fromJson(json).array()) {
        const QJsonObject o = v.toObject();
        ConnectDevice d;
        d.name    = o.value("name").toString();
        d.addr    = o.value("addr").toString();
        d.client  = o.value("client").toString();
        d.version = o.value("version").toString();
        d.reachable = o.value("reachable").toBool(true);
        d.paired  = o.value("paired").toBool();
        out.push_back(d);
    }
    return out;
}

// Friendly device type from a client id (mirrors the engine + the other GUIs).
QString deviceTypeLabel(const QString &client) {
    if (client == QLatin1String("tui"))     return QCoreApplication::translate("MainWindow", "Terminal");
    if (client == QLatin1String("darwin") || client == QLatin1String("macos"))
        return QStringLiteral("macOS");
    if (client == QLatin1String("windows")) return QStringLiteral("Windows");
    if (client == QLatin1String("linux") || client == QLatin1String("gnome") ||
        client == QLatin1String("kde"))
        return QStringLiteral("Linux");
    if (client.isEmpty())                   return QStringLiteral("OpenDeezer");
    return client;
}

// The app icon: prefer the embedded official logo (Qt resource), then the
// installed theme icon, then a drawn Deezer-purple disc as a last resort.
QIcon appIcon() {
    QIcon embedded(QStringLiteral(":/opendeezer.png"));
    if (!embedded.isNull())
        return embedded;
    QIcon themed = QIcon::fromTheme(QStringLiteral("org.opendeezer.OpenDeezer"));
    if (!themed.isNull())
        return themed;
    QPixmap pm(64, 64);
    pm.fill(Qt::transparent);
    QPainter p(&pm);
    p.setRenderHint(QPainter::Antialiasing);
    p.setBrush(QColor(0xA2, 0x38, 0xFF)); // the logo color, on any theme
    p.setPen(Qt::NoPen);
    p.drawEllipse(2, 2, 60, 60);
    QFont f = p.font();
    f.setPointSize(30);
    f.setBold(true);
    p.setFont(f);
    p.setPen(Qt::white);
    p.drawText(pm.rect(), Qt::AlignCenter, QStringLiteral("♪")); // ♪
    p.end();
    return QIcon(pm);
}

} // namespace

// ---------------------------------------------------------------------------

MainWindow::MainWindow(QWidget *parent) : QMainWindow(parent) {
    setWindowTitle("OpenDeezer");
    setWindowIcon(appIcon());
    setMinimumSize(680, 500); // half of a small screen

    // Identify this front-end on the LAN for OpenDeezer Connect (discovery +
    // /whoami). Must run before DZInit; "kde" maps to a "Linux" device type.
    {
        QByteArray client = "kde";
        QByteArray device = "OpenDeezer (KDE)";
        DZSetClientInfo(cstr(client), cstr(device));
    }

    // Restrict config directory and credentials to the current user (0700 / 0600)
    // before reading anything; DZTightenConfig only adjusts modes and opens nothing.
    DZTightenConfig();

    // Load persisted settings (config dir lives alongside arl.txt).
    const QString cfg = settingsPath();
    QDir().mkpath(QFileInfo(cfg).absolutePath());
    DZTightenConfig();
    m_quality = SettingsDialog::loadQuality(cfg);
    m_closeToTray = SettingsDialog::loadCloseToTray(cfg);

    // The "Up Next" dock is added to the QMainWindow before the menu so the View
    // menu can expose its toggle action.
    buildQueueDock();
    buildMenu();
    buildSidebar();

    m_stack = new QStackedWidget;
    m_stack->addWidget(buildHomePage());            // index 0
    m_stack->addWidget(buildTracksPage());          // index 1
    m_stack->addWidget(buildPlaylistsPage());       // index 2
    m_stack->addWidget(buildSearchPage());          // index 3
    m_stack->addWidget(buildLyricsPage());          // index 4
    m_stack->addWidget(buildArtistPage());          // index 5
    m_stack->addWidget(buildChartsPage());          // index 6
    m_stack->addWidget(buildPodcastsPage());        // index 7
    m_stack->addWidget(buildPodcastEpisodesPage()); // index 8
    m_stack->addWidget(buildHistoryPage());         // index 9
    m_stack->addWidget(buildExplorePage());         // index 10
    m_flowPage = new FlowPage(*this);
    m_stack->addWidget(m_flowPage);                 // index 11
    connect(m_stack, &QStackedWidget::currentChanged, this, &MainWindow::leaveFlow);
    // An open move and an open menu are about the songs that were shown.
    connect(this, &MainWindow::listenerChanging, this, &MainWindow::retirePlaylistOrder);
    connect(m_stack, &QStackedWidget::currentChanged, this, [this](int page) {
        if (page != 1)
            retirePlaylistOrder();
    });

    m_splitter = new QSplitter(Qt::Horizontal);
    m_splitter->addWidget(m_sidebar);
    m_splitter->addWidget(m_stack);
    m_splitter->setStretchFactor(1, 1);
    m_splitter->setCollapsible(1, false);
    m_splitter->setSizes({200, 800});

    auto *central = new QWidget;
    auto *v = new QVBoxLayout(central);
    v->setContentsMargins(0, 0, 0, 0);
    v->setSpacing(0);
    v->addWidget(m_splitter, 1);
    v->addWidget(buildTransport());
    m_centralLayout = v; // update banner inserts itself at row 0, above the splitter

    // The whole app lives in a top-level stack so the No-Internet retry page can
    // take over the window (without tearing down the live widgets) on an offline
    // login, then hand back to the app on a successful retry (see showNoInternet).
    m_rootStack = new QStackedWidget;
    m_rootStack->addWidget(central);   // index 0: the app
    setCentralWidget(m_rootStack);
    restoreWindow();

    // One GUI-thread poll timer drives the seek bar, the play/pause icon and
    // auto-advance. Only cheap, non-blocking DZ* state reads happen here.
    m_poll = new QTimer(this);
    m_poll->setInterval(300);
    connect(m_poll, &QTimer::timeout, this, &MainWindow::tick);

    setupMpris();   // session-bus media controls / now-playing
    setupTray();    // background playback + close-to-tray
    checkForUpdates(); // once per launch, background, non-intrusive (no login needed)

    statusBar()->showMessage(tr("Logging in…"));
    // Defer to the event loop: startLogin() may exec() the modal login dialog,
    // and running that nested loop from inside the constructor (before the main
    // window is shown / app.exec() runs) blocks construction so no window ever
    // appears. singleShot(0) fires it after the window is up.
    QTimer::singleShot(0, this, &MainWindow::startLogin);
}

// Worker lambdas capture `this` and post results back with
// QMetaObject::invokeMethod(this, ...), but this window is a stack object in
// opendeezer_run destroyed the moment app.exec() returns — drain both pools
// before the memory (and, in the dlopen'd launcher case, the code) goes away.
// Results already queued to the dead event loop are purged by ~QObject.
MainWindow::~MainWindow() {
    retirePlaylistOrder();
    DZCancelDeviceScan(m_connectScan);
    m_artPool.waitForDone();
    QThreadPool::globalInstance()->waitForDone();
}

// ---- OS integration: MPRIS, tray, settings --------------------------------

QString MainWindow::settingsPath() const {
    // Live next to arl.txt under the app config dir (~/.config/opendeezer).
    return QDir::homePath() + "/.config/opendeezer/settings.ini";
}

// Register on the session bus and wire every MPRIS command to MainWindow's own
// existing transport handlers — no playback logic is duplicated here.
void MainWindow::setupMpris() {
    m_mpris = new MprisController(this);
    if (!m_mpris->registerOnBus()) {
        // No usable session bus (e.g. headless) — degrade silently.
        return;
    }
    connect(m_mpris, &MprisController::playPauseRequested, this, &MainWindow::togglePause);
    connect(m_mpris, &MprisController::nextRequested,      this, &MainWindow::next);
    connect(m_mpris, &MprisController::prevRequested,      this, &MainWindow::prev);
    // Transport commands become blocking HTTP requests (15 s timeout) when
    // routed to a Connect device — keep them off the GUI thread like every
    // other blocking DZ call.
    connect(m_mpris, &MprisController::playRequested,  this,
            [] { QtConcurrent::run([] { DZResume(); }); });
    connect(m_mpris, &MprisController::pauseRequested, this,
            [] { QtConcurrent::run([] { DZPause(); }); });
    connect(m_mpris, &MprisController::stopRequested,  this,
            [this] { m_flowPage->retire(); QtConcurrent::run([] { DZStop(); }); });
    connect(m_mpris, &MprisController::seekRequested, this, [this](qlonglong offUs) {
        // MPRIS Seek is relative (µs); the engine seeks to an absolute ms.
        const qint64 target = qMax<qint64>(0, DZPositionMS() + offUs / 1000);
        QtConcurrent::run([target] { DZSeek(target); });
        m_mpris->notifySeeked(target);
    });
    connect(m_mpris, &MprisController::setPositionRequested, this, [this](qlonglong posUs) {
        const qint64 ms = qMax<qint64>(0, posUs / 1000);
        QtConcurrent::run([ms] { DZSeek(ms); });
        m_mpris->notifySeeked(ms);
    });
    connect(m_mpris, &MprisController::volumeChangeRequested, this, [this](double v) {
        m_vol->setValue(static_cast<int>(qRound(qBound(0.0, v, 1.0) * 100)));
    });
    connect(m_mpris, &MprisController::rateChangeRequested, this, [this](double v) {
        if (episodeHere()) // a song has no other speed
            DZSetEpisodeSpeed(v);
        syncSpeed(episodeHere());
    });
    connect(m_mpris, &MprisController::raiseRequested, this, [this] {
        showNormal();
        raise();
        activateWindow();
    });
    connect(m_mpris, &MprisController::quitRequested, this, &MainWindow::quitApp);
}

// A tray icon keeps the app reachable while the window is hidden and playback
// continues in the background. Only created when a system tray is available.
void MainWindow::setupTray() {
    if (!QSystemTrayIcon::isSystemTrayAvailable())
        return;
    m_tray = new QSystemTrayIcon(appIcon(), this);
    m_tray->setToolTip(QStringLiteral("OpenDeezer"));

    auto *menu = new QMenu(this);
    auto *restore = menu->addAction(tr("Show OpenDeezer"));
    connect(restore, &QAction::triggered, this, [this] {
        showNormal();
        raise();
        activateWindow();
    });
    menu->addSeparator();
    auto *quit = menu->addAction(tr("Quit"));
    connect(quit, &QAction::triggered, this, &MainWindow::quitApp);
    m_tray->setContextMenu(menu);

    connect(m_tray, &QSystemTrayIcon::activated, this,
            [this](QSystemTrayIcon::ActivationReason reason) {
                if (reason == QSystemTrayIcon::Trigger ||
                    reason == QSystemTrayIcon::DoubleClick) {
                    if (isVisible()) {
                        hide();
                    } else {
                        showNormal();
                        raise();
                        activateWindow();
                    }
                }
            });
    m_tray->show();
}

void MainWindow::openRecommendations(QWidget *parent) {
    if (!m_loggedIn || m_profileSwitching || m_listenerKey.isEmpty()) return;
    const auto listener = m_listenerKey;
    const int generation = m_listenerGen;
    Recommendations dialog(listener, [this, listener, generation] {
        return m_loggedIn && !m_profileSwitching && listener == m_listenerKey && generation == m_listenerGen;
    }, parent);
    dialog.exec();
}

void MainWindow::openSettings() {
    // Enumerate output devices (local hardware enumeration — not network) and the
    // engine's currently selected device, then hand both to the dialog.
    QVector<AudioDevice> devices;
    QString curDevice;
    if (m_loggedIn) {
        const QJsonObject obj =
            QJsonDocument::fromJson(takeJson(DZAudioDevicesJSON())).object();
        for (const QJsonValue &v : obj.value("devices").toArray()) {
            const QJsonObject d = v.toObject();
            AudioDevice dev;
            dev.id        = d.value("id").toString();
            dev.name      = d.value("name").toString();
            dev.isDefault = d.value("isDefault").toBool();
            devices.push_back(dev);
        }
        if (char *c = DZCurrentAudioDevice()) {
            curDevice = QString::fromUtf8(c);
            DZFree(c);
        }
    }

    SettingsDialog dlg(settingsPath(), devices, curDevice, m_premium, m_listenerKey, this);
    connect(this, &MainWindow::listenerChanging, &dlg, &SettingsDialog::listenerChanging);
    if (m_profileSwitching) emit dlg.listenerChanging();
    connect(&dlg, &SettingsDialog::qualityChanged, this, &MainWindow::applyQuality);
    connect(&dlg, &SettingsDialog::replayGainChanged, this, &MainWindow::applyReplayGain);
    connect(&dlg, &SettingsDialog::closeToTrayChanged, this,
            [this](bool on) { m_closeToTray = on; });
    connect(&dlg, &SettingsDialog::outputDeviceChanged, this, &MainWindow::applyAudioDevice);
    connect(&dlg, &SettingsDialog::gaplessChanged, this, &MainWindow::applyGapless);
    connect(&dlg, &SettingsDialog::crossfadeChanged, this, &MainWindow::applyCrossfade);
    connect(&dlg, &SettingsDialog::cacheChanged, this, &MainWindow::reloadOfflineIds);
    // A removal also has to leave the No-Internet page's list (no-op elsewhere).
    connect(&dlg, &SettingsDialog::cacheChanged, this, &MainWindow::refreshOfflineList);
    connect(&dlg, &SettingsDialog::recommendationsRequested, this, [this, &dlg] {
        openRecommendations(&dlg);
    });
    dlg.exec();
}

// Phone Remote: a modal dialog with an enable toggle. When on, shows a 512×512
// QR PNG (from DZWebRemoteQRPNG — rendered via QPixmap::loadFromData, the same
// path used for cover-art bytes), the 6-digit pairing code (large, monospace,
// accent colour) and the URL (selectable text). All values come from
// DZWebRemoteInfoJSON, which is re-read on every toggle so the display is always
// current. Disabled by default; LAN-only; no data leaves the local network.
void MainWindow::openPhoneRemote() {
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Phone Remote"));
    dlg.setMinimumWidth(360);
    auto *v = new QVBoxLayout(&dlg);
    v->setSpacing(10);

    auto *toggle = new QCheckBox(tr("Enable Phone Remote"));
    v->addWidget(toggle);

    // Container for QR / code / URL — shown only when the remote is enabled.
    auto *remoteBox = new QWidget;
    auto *rv = new QVBoxLayout(remoteBox);
    rv->setContentsMargins(0, 8, 0, 0);
    rv->setSpacing(8);

    // QR image: 200×200 display of the 512×512 PNG from DZWebRemoteQRPNG.
    auto *qrLabel = new QLabel;
    qrLabel->setAlignment(Qt::AlignHCenter | Qt::AlignVCenter);
    qrLabel->setFixedSize(200, 200);
    qrLabel->setAccessibleName(tr("QR code with the address of the remote"));
    rv->addWidget(qrLabel, 0, Qt::AlignHCenter);

    // Six-digit pairing code: large, monospace, Deezer accent.
    auto *codeLabel = new QLabel;
    codeLabel->setAlignment(Qt::AlignHCenter);
    {
        QFont f = codeLabel->font();
        f.setFamily(QStringLiteral("Monospace"));
        f.setStyleHint(QFont::Monospace);
        f.setFixedPitch(true);
        f.setPointSize(f.pointSize() + 10);
        f.setBold(true);
        codeLabel->setFont(f);
    }
    codeLabel->setForegroundRole(QPalette::Link);
    codeLabel->setTextInteractionFlags(Qt::TextSelectableByMouse | Qt::TextSelectableByKeyboard);
    rv->addWidget(codeLabel, 0, Qt::AlignHCenter);

    // URL text: selectable so the user can copy it manually.
    auto *urlLabel = new QLabel;
    urlLabel->setAlignment(Qt::AlignHCenter);
    urlLabel->setTextInteractionFlags(Qt::TextSelectableByMouse | Qt::TextSelectableByKeyboard);
    urlLabel->setWordWrap(true);
    rv->addWidget(urlLabel, 0, Qt::AlignHCenter);

    auto *hint = new QLabel(
        tr("Scan with your phone (same Wi-Fi), then enter the code."));
    hint->setAlignment(Qt::AlignHCenter);
    hint->setWordWrap(true);
    rv->addWidget(hint, 0, Qt::AlignHCenter);

    v->addWidget(remoteBox);

    auto *bb = new QDialogButtonBox(QDialogButtonBox::Close);
    v->addWidget(bb);
    connect(bb, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);

    // Read DZWebRemoteInfoJSON + DZWebRemoteQRPNG and update all widgets.
    // Called on open (to reflect the engine's current state) and on every toggle.
    auto refreshInfo = [&]() {
        const QByteArray infoJson = takeJson(DZWebRemoteInfoJSON());
        const QJsonObject info = QJsonDocument::fromJson(infoJson).object();
        const bool on = info.value("enabled").toBool();
        remoteBox->setVisible(on);
        if (on) {
            const auto connectCode = info.value("connectCode").toString();
            QString code = info.value("code").toString();
            if (!connectCode.isEmpty())
                code += QStringLiteral("\nConnect: ") + connectCode;
            codeLabel->setText(code);
            urlLabel->setText(info.value("url").toString());
            // Load the QR PNG directly from raw bytes — same path as cover-art
            // loading (DZFetch → QImage::fromData), just without the network fetch.
            int qrLen = 0;
            unsigned char *qrData = DZWebRemoteQRPNG(&qrLen);
            if (qrData && qrLen > 0) {
                const QByteArray pngBytes(reinterpret_cast<const char *>(qrData), qrLen);
                QPixmap qrPix;
                if (qrPix.loadFromData(pngBytes, "PNG") && !qrPix.isNull())
                    qrLabel->setPixmap(qrPix.scaled(
                        200, 200, Qt::KeepAspectRatio, Qt::SmoothTransformation));
                DZFreeBytes(qrData);
            }
        }
        dlg.adjustSize();
    };

    // Seed the toggle from the engine's current state. Connect the signal only
    // after seeding so the handler doesn't fire on the programmatic setChecked.
    {
        const QByteArray j = takeJson(DZWebRemoteInfoJSON());
        toggle->setChecked(
            QJsonDocument::fromJson(j).object().value("enabled").toBool());
    }
    connect(toggle, &QCheckBox::toggled, &dlg, [&](bool on) {
        DZWebRemoteSetEnabled(on ? 1 : 0);
        refreshInfo();
    });
    refreshInfo(); // initial render (seeds QR/code/URL or hides the box)
    // The engine refuses it while this computer is a player of the tailnet.
    const QString tailnet = QJsonDocument::fromJson(takeJson(DZTailnetStatusJSON()))
                                .object().value("state").toString();
    if (tailnet == QLatin1String("ready") || tailnet == QLatin1String("starting")) {
        toggle->setEnabled(false);
        auto *why = new QLabel(tr("Not while this computer is controlled through Tailscale."));
        why->setWordWrap(true);
        v->insertWidget(1, why);
    }

    dlg.exec();
}

// Once-per-launch GitHub release check. Called directly from the constructor —
// safe because the actual work runs on a QtConcurrent worker thread, so this
// returns immediately and never blocks startup. Never downloads or installs
// anything. Silent on a network failure or when already up to date; only
// surfaces a banner when a newer release actually exists. Doesn't need a
// logged-in client.
void MainWindow::checkForUpdates() {
    QtConcurrent::run([this] {
        const QByteArray j = takeJson(DZCheckUpdateJSON());
        QMetaObject::invokeMethod(this, [this, j] {
            const QJsonObject o = QJsonDocument::fromJson(j).object();
            if (!o.value("hasUpdate").toBool())
                return; // up to date, draft/prerelease, or the check failed
            showUpdateBanner(o.value("latest").toString(),
                            o.value("url").toString(),
                            o.value("notes").toString());
        });
    });
}

// A small dismissible bar across the top of the window: "OpenDeezer <latest>
// available" plus a Download button that opens the GitHub release page in the
// user's browser (QDesktopServices — no in-app download/install). Inserted at
// the top of the central layout, above the sidebar/content splitter.
void MainWindow::showUpdateBanner(const QString &latest, const QString &url,
                                  const QString &notes) {
    if (m_updateBanner || !m_centralLayout)
        return; // already showing, or the window isn't built yet

    auto *bar = new QFrame;
    bar->setFrameShape(QFrame::StyledPanel);
    bar->setAutoFillBackground(true);
    bar->setBackgroundRole(QPalette::AlternateBase);
    auto *h = new QHBoxLayout(bar);
    h->setContentsMargins(14, 6, 8, 6);

    auto *label = new QLabel(tr("OpenDeezer %1 available").arg(latest));
    label->setForegroundRole(QPalette::Text); // the pair of AlternateBase
    h->addWidget(label);
    h->addStretch(1);

    if (!notes.isEmpty()) {
        auto *notesBtn = new QPushButton(tr("Release notes"));
        connect(notesBtn, &QPushButton::clicked, this, [this, latest, notes] {
            QMessageBox::information(this, QStringLiteral("OpenDeezer %1").arg(latest), notes);
        });
        h->addWidget(notesBtn);
    }

    auto *download = new QPushButton(tr("Download"));
    connect(download, &QPushButton::clicked, this,
            [url] { QDesktopServices::openUrl(QUrl(url)); });
    h->addWidget(download);

    auto *dismiss = iconButton(style()->standardIcon(QStyle::SP_TitleBarCloseButton),
                               tr("Dismiss"));
    connect(dismiss, &QToolButton::clicked, this, [this] {
        if (m_updateBanner) {
            m_updateBanner->deleteLater();
            m_updateBanner = nullptr;
        }
    });
    h->addWidget(dismiss);

    m_centralLayout->insertWidget(0, bar);
    m_updateBanner = bar;
}

// Parse DZAccountJSON {name,offer,canHq,canHifi,premium,loggedIn} into the cached
// tier fields used by the About box, status bar, the quality entitlement note and
// the Free-account block (premium=false ⇒ can't stream on-demand).
void MainWindow::applyAccount(const QByteArray &json) {
    const QJsonObject o = QJsonDocument::fromJson(json).object();
    m_accountName  = o.value("name").toString();
    m_accountOffer = o.value("offer").toString();
    m_canHq        = o.value("canHq").toBool();
    m_canHifi      = o.value("canHifi").toBool();
    m_premium      = o.value("premium").toBool();
    m_haveAccount  = o.value("loggedIn").toBool() || !m_accountName.isEmpty();
}

void MainWindow::applyQuality(int level) {
    m_quality = level;
    DZSetQuality(level);
    const QString names[] = {tr("Normal (MP3 128)"), tr("High (MP3 320)"),
                             tr("HiFi (FLAC)")};
    QString msg = tr("Quality: %1").arg(names[level < 0 ? 0 : (level > 2 ? 2 : level)]);
    // Note when the chosen tier exceeds the account's entitlement; the engine
    // transparently falls back, so this is informational only.
    if (m_haveAccount) {
        if (level >= 2 && !m_canHifi)
            msg += tr(" — your plan has no HiFi; the engine will fall back");
        else if (level >= 1 && !m_canHq)
            msg += tr(" — your plan has no High quality; the engine will fall back");
    }
    statusBar()->showMessage(msg, 4000);
}

void MainWindow::applyReplayGain(bool on) {
    m_replayGain = on;
    DZSetReplayGain(on ? 1 : 0);
    statusBar()->showMessage(on ? tr("ReplayGain: on")
                                : tr("ReplayGain: off"), 3000);
}

// Switching the output device reinitialises the audio backend, which can briefly
// block — do it off the GUI thread.
void MainWindow::applyAudioDevice(const QString &deviceId) {
    const QByteArray idb = deviceId.toUtf8();
    QtConcurrent::run([this, idb] {
        const int ok = DZSetAudioDevice(cstr(idb));
        QMetaObject::invokeMethod(this, [this, ok] {
            statusBar()->showMessage(ok ? tr("Output device changed")
                                        : tr("Couldn't change output device"),
                                     3000);
        }, Qt::QueuedConnection);
    });
}

void MainWindow::applyGapless(bool on) {
    m_gapless = on;
    DZSetGapless(on ? 1 : 0);
    statusBar()->showMessage(on ? tr("Gapless: on")
                                : tr("Gapless: off"), 3000);
    // Keep the next-track preload in sync with the new setting.
    preloadNext();
}

void MainWindow::applyCrossfade(int ms) {
    m_crossfadeMs = ms;
    DZSetCrossfadeMS(ms);
    statusBar()->showMessage(ms > 0
        ? tr("Crossfade: %1s").arg(ms / 1000)
        : tr("Crossfade: off"), 3000);
    preloadNext();
}

void MainWindow::quitApp() {
    m_forceQuit = true;
    if (m_tray)
        m_tray->hide();
    close();
}

// List items hold a fixed color, unlike widgets, so the highlighted ones are
// painted again when the system switches between light and dark.
void MainWindow::changeEvent(QEvent *event) {
    QMainWindow::changeEvent(event);
    if (event->type() != QEvent::PaletteChange || !m_lyricsList)
        return;
    if (m_lyricsActiveRow >= 0 && m_lyricsActiveRow < m_lyricsList->count())
        markActive(m_lyricsList->item(m_lyricsActiveRow), true);
    refreshRowMarks();
    refreshQueuePanel();
    if (!m_hasCurrent)
        m_cover->setPixmap(placeholderPix(56));
}

// Honour the close-to-tray setting: hide to the tray and keep the engine
// playing, unless the user explicitly chose Quit.
void MainWindow::closeEvent(QCloseEvent *event) {
    saveWindow();
    retirePlaylistOrder();
    if (!m_forceQuit && m_closeToTray && m_tray) {
        if (m_loggedIn && m_hasPlayed)
            QtConcurrent::run([] { DZSessionSave(); });
        hide();
        event->ignore();
        if (!m_trayHintShown) {
            m_tray->showMessage(QStringLiteral("OpenDeezer"),
                                tr("Still playing in the background."),
                                appIcon(), 4000);
            m_trayHintShown = true;
        }
        return;
    }
    // Save the session BEFORE DZStop() resets playback state/position; both run
    // sequentially on one worker, and the destructor drains the pool on exit.
    const bool shouldSave = m_loggedIn && m_hasPlayed;
    QtConcurrent::run([shouldSave] {
        if (shouldSave)
            DZSessionSave();
        DZStop();
    });
    QMainWindow::closeEvent(event);
    qApp->quit();
}

// ---- menu -----------------------------------------------------------------

void MainWindow::buildMenu() {
    auto *file = menuBar()->addMenu(tr("&File"));
    // Reachable even when already auto-logged-in from a stored ARL — opens the
    // Deezer web-login dialog on demand (sign in / switch account).
    auto *login = file->addAction(tr("&Log in / Switch account…"));
    connect(login, &QAction::triggered, this, [this] { promptLogin(); });
    m_switchProfileAction = file->addAction(tr("Switch &profile…"));
    m_switchProfileAction->setEnabled(false);
    connect(m_switchProfileAction, &QAction::triggered, this, &MainWindow::openProfilePicker);
    file->addSeparator();
    auto *settings = file->addAction(tr("&Settings…"));
    // QKeySequence::Preferences is empty on Linux. The first one is Plasma's own.
    settings->setShortcuts({QKeySequence(QStringLiteral("Ctrl+Shift+,")),
                            QKeySequence(QStringLiteral("Ctrl+,"))});
    connect(settings, &QAction::triggered, this, &MainWindow::openSettings);
    auto *phoneRemote = file->addAction(tr("Phone &Remote…"));
    connect(phoneRemote, &QAction::triggered, this, &MainWindow::openPhoneRemote);
    file->addSeparator();
    auto *quit = file->addAction(tr("&Quit"));
    quit->setShortcut(QKeySequence::Quit);
    connect(quit, &QAction::triggered, this, &MainWindow::quitApp);

    auto *edit = menuBar()->addMenu(tr("&Edit"));
    auto *search = edit->addAction(tr("&Search"));
    search->setShortcut(QKeySequence::Find);
    connect(search, &QAction::triggered, this, [this] {
        // Selecting the sidebar row performs the normal page transition and
        // focuses the search field in onSidebarChanged(). It says nothing when
        // the row is selected already, with an album open over the results.
        if (m_sidebar->currentRow() == 4)
            onSidebarChanged(4);
        else
            m_sidebar->setCurrentRow(4);
    });

    auto *view = menuBar()->addMenu(tr("&View"));
    m_backAction = view->addAction(style()->standardIcon(QStyle::SP_ArrowBack), tr("Back"));
    m_backAction->setShortcuts(QKeySequence::Back);
    m_backAction->setEnabled(false);
    connect(m_backAction, &QAction::triggered, this, &MainWindow::goBack);
    auto *refresh = view->addAction(theme::icon({"view-refresh"}), tr("Refresh"));
    refresh->setShortcuts(QKeySequence::Refresh);
    connect(refresh, &QAction::triggered, this, &MainWindow::refreshPage);
    view->addSeparator();
    connect(view->addAction(theme::icon({"folder-download", "folder-downloads"}), tr("Downloads")),
            &QAction::triggered, this, [this] { openDownloads(); });
    connect(view->addAction(theme::icon({"cloud-download", "folder-download"}), tr("Offline collections")),
            &QAction::triggered, this, [this] { openOfflineShelf(); });
    if (m_queueDock) {
        // QDockWidget's own toggle action: checked mirrors visibility, and it
        // shows/hides the dock. Give it a friendlier label + shortcut.
        QAction *q = m_queueDock->toggleViewAction();
        q->setText(tr("&Up Next queue"));
        q->setShortcut(QKeySequence(QStringLiteral("Ctrl+U")));
        view->addAction(q);
    }
    connect(view, &QMenu::aboutToShow, this, [view] { addMnemonics(view); });

    buildPlaybackMenu();

    auto *help = menuBar()->addMenu(tr("&Help"));
    auto *about = help->addAction(tr("&About OpenDeezer"));
    connect(about, &QAction::triggered, this, [this] {
        QString text =
            QStringLiteral("<h3>OpenDeezer 4.1.1</h3><p>") +
            tr("A Deezer client for the desktop.") + QStringLiteral("</p>");
        // Show the signed-in account tier (from DZAccountJSON) when available.
        if (m_haveAccount && !m_accountName.isEmpty())
            text += tr("<p>Signed in as <b>%1</b> · %2</p>")
                        .arg(m_accountName.toHtmlEscaped(),
                             m_accountOffer.toHtmlEscaped());
        text += tr("<p>By <b>Cycl0o0</b>.<br>Licensed under <b>AGPL-3.0</b>.</p>");
        QMessageBox::about(this, tr("About OpenDeezer"), text);
    });
}

// ---- sidebar --------------------------------------------------------------

void MainWindow::buildSidebar() {
    m_sidebar = new QListWidget;
    m_sidebar->setMaximumWidth(240);
    m_sidebar->setAccessibleName(tr("Navigation"));
    m_sidebar->setIconSize(QSize(22, 22));
    auto add = [this](std::initializer_list<const char *> icons, const QString &label) {
        m_sidebar->addItem(new QListWidgetItem(theme::icon(icons), label));
    };
    add({"go-home"}, tr("Home"));                                        // 0
    add({"love", "emblem-favorite"}, tr("Liked Songs"));                 // 1
    add({"media-playback-playing", "media-playback-start"}, QStringLiteral("Flow")); // 2
    add({"view-media-playlist"}, tr("Library"));                         // 3
    add({"edit-find", "search"}, tr("Search"));                          // 4
    add({"office-chart-bar", "rating"}, tr("Charts"));                   // 5
    add({"compass", "applications-internet"}, tr("Explore"));            // 6
    add({"audio-input-microphone", "podcast"}, tr("Podcasts"));          // 7
    add({"document-open-recent", "view-history"}, tr("Recently played")); // 8
    m_sidebar->setMinimumWidth(qMin(240, m_sidebar->sizeHintForColumn(0) + 2 * m_sidebar->frameWidth()));
    connect(m_sidebar, &QListWidget::currentRowChanged, this, &MainWindow::onSidebarChanged);
    // The row of the section one is already in closes the pages opened from it.
    auto choose = [this] {
        if (!m_back.isEmpty())
            onSidebarChanged(m_sidebar->currentRow());
    };
    connect(m_sidebar, &QListWidget::itemClicked, this, choose);
    connect(m_sidebar, &QListWidget::itemActivated, this, choose);
}

void MainWindow::onSidebarChanged(int row) {
    forgetPages();
    switch (row) {
    case 0:                                 // Home
        m_stack->setCurrentIndex(0);
        loadHome();
        break;
    case 1:                                 // Liked Songs
    {
        Place liked{1, tr("Liked Songs")};
        liked.liked = true; // it can be saved offline
        showList(liked);
        loadFavorites();
        break;
    }
    case 2:                                 // Flow
        loadFlow();
        break;
    case 3:                                 // Library
        m_stack->setCurrentIndex(2);
        loadPlaylists();
        break;
    case 4:                                 // Search
        m_stack->setCurrentIndex(3);
        m_searchEdit->setFocus();
        if (m_searchEdit->text().isEmpty())
            showSearch(); // the recent ones
        break;
    case 5:                                 // Charts
        showCharts({}, tr("Charts"));
        break;
    case 6:                                 // Explore
        m_stack->setCurrentIndex(10);
        loadExplore();
        break;
    case 7:                                 // Podcasts
        m_stack->setCurrentIndex(7);
        showSavedPodcasts();
        if (m_podcastSearchEdit)
            m_podcastSearchEdit->setFocus();
        break;
    case 8:                                 // Recently played + listening stats
        m_stack->setCurrentIndex(9);
        loadHistory();
        break;
    default:
        break;
    }
}

// ---- pages ----------------------------------------------------------------

// Home: the Discovery Home landing page. Wrapped in a QScrollArea so it scrolls
// when the window is short. Built once; data is populated by loadHome() each time
// the page becomes visible (the greeting is also refreshed for the time of day).
QWidget *MainWindow::buildHomePage() {
    auto *scroll = new QScrollArea;
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);

    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);
    v->setContentsMargins(20, 20, 20, 20);
    v->setSpacing(18);

    // --- Time-based greeting (large, bold) ---
    {
        const int h = QTime::currentTime().hour();
        const QString greet = h < 12 ? tr("Good morning")
                            : h < 18 ? tr("Good afternoon")
                                     : tr("Good evening");
        m_homeGreeting = new QLabel(greet);
        QFont f = m_homeGreeting->font();
        f.setPointSize(f.pointSize() + 12);
        f.setBold(true);
        m_homeGreeting->setFont(f);
    }
    v->addWidget(m_homeGreeting);
    v->addWidget(m_homeFailed = failedLabel());

    // --- On-demand Resume card (shown only when DZSessionJSON has a saved session) ---
    {
        m_resumeCard = new QFrame;
        m_resumeCard->setAccessibleName(tr("Resume listening"));
        m_resumeCard->setFrameShape(QFrame::StyledPanel);
        m_resumeCard->setAutoFillBackground(true);
        m_resumeCard->setBackgroundRole(QPalette::AlternateBase);
        auto *rh = new QHBoxLayout(m_resumeCard);
        rh->setContentsMargins(16, 12, 16, 12);
        rh->setSpacing(12);

        auto *rv = new QVBoxLayout;
        rv->setSpacing(2);
        auto *rTitle = new QLabel(tr("Resume listening"));
        QFont rf = rTitle->font();
        rf.setBold(true);
        rTitle->setFont(rf);
        rTitle->setForegroundRole(QPalette::Text);
        rv->addWidget(rTitle);

        m_resumeDetail = new QLabel;
        m_resumeDetail->setForegroundRole(QPalette::Text);
        m_resumeDetail->setWordWrap(true);
        rv->addWidget(m_resumeDetail);
        rh->addLayout(rv, 1);

        m_resumeBtn = new QPushButton(tr("Resume"));
        m_resumeBtn->setAccessibleName(tr("Resume listening"));
        m_resumeBtn->setAccessibleDescription(
            tr("Restore your saved queue and playback position"));
        m_resumeBtn->setIcon(style()->standardIcon(QStyle::SP_MediaPlay));
        connect(m_resumeBtn, &QPushButton::clicked, this, &MainWindow::resumeSavedSession);
        rh->addWidget(m_resumeBtn);

        auto *dismiss = iconButton(style()->standardIcon(QStyle::SP_TitleBarCloseButton),
                                   tr("Dismiss"));
        connect(dismiss, &QToolButton::clicked, this, [this] {
            if (m_profileSwitching) return; // the engine may have the next listener
            if (DZSessionClearFor(cstr(m_listenerKey)) == 1)
                m_resumeCard->setVisible(false);
            else
                statusBar()->showMessage(tr("Couldn't delete the saved session"), 4000);
        });
        rh->addWidget(dismiss);

        m_resumeCard->setVisible(false);
        v->addWidget(m_resumeCard);
    }

    // --- Quick-pick row: Liked Songs · Flow · Charts · Podcasts ---
    // Each button triggers the same sidebar action the nav items already use, so
    // the sidebar selection stays in sync.
    {
        auto *sectionLabel = new QLabel(tr("Quick pick"));
        QFont sf = sectionLabel->font();
        sf.setPointSize(sf.pointSize() + 2);
        sf.setBold(true);
        sectionLabel->setFont(sf);
        v->addWidget(sectionLabel);

        struct QuickCard { QString label; int sidebarRow; };
        const QuickCard kQuickCards[] = {
            { tr("Liked Songs"), 1 },
            { QStringLiteral("Flow"), 2 }, // brand, never translated
            { tr("Charts"),      5 },
            { tr("Podcasts"),    7 },
        };
        auto *row = new QHBoxLayout;
        row->setSpacing(12);
        for (const QuickCard &c : kQuickCards) {
            auto *btn = new QToolButton;
            btn->setText(c.label);
            btn->setIcon(m_sidebar->item(c.sidebarRow)->icon());
            btn->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
            btn->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Fixed);
            btn->setMinimumHeight(48);
            const int row_ = c.sidebarRow;
            connect(btn, &QToolButton::clicked, this, [this, row_] { m_sidebar->setCurrentRow(row_); });
            row->addWidget(btn);
        }
        v->addLayout(row);
    }

    // --- What Deezer picks for the listener; without that, Top Tracks ---
    m_homePicks = new QWidget;
    m_homePicks->hide();
    v->addWidget(m_homePicks);

    // --- Top Tracks horizontal rail ---
    // Single-row, left-to-right, horizontal scroll; activating an item plays it.
    {
        auto *sectionLabel = m_homeTracksTitle = new QLabel(tr("Top Tracks"));
        QFont sf = sectionLabel->font();
        sf.setPointSize(sf.pointSize() + 2);
        sf.setBold(true);
        sectionLabel->setFont(sf);
        v->addWidget(sectionLabel);

        m_homeTracksRail = new QListWidget;
        m_homeTracksRail->setAccessibleName(tr("Top Tracks"));
        m_homeTracksRail->setViewMode(QListView::IconMode);
        m_homeTracksRail->setFlow(QListView::LeftToRight);
        m_homeTracksRail->setWrapping(false);
        m_homeTracksRail->setIconSize(QSize(80, 80));
        m_homeTracksRail->setGridSize(QSize(112, 138));
        m_homeTracksRail->setResizeMode(QListView::Fixed);
        m_homeTracksRail->setMovement(QListView::Static);
        m_homeTracksRail->setWordWrap(true);
        m_homeTracksRail->setFixedHeight(162);
        m_homeTracksRail->setVerticalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        m_homeTracksRail->setHorizontalScrollBarPolicy(Qt::ScrollBarAsNeeded);
        connect(m_homeTracksRail, &QListWidget::itemActivated, this,
                [this](QListWidgetItem *it) {
                    const int idx = it->data(Qt::UserRole).toInt();
                    if (idx >= 0 && idx < m_homeTracks.size())
                        playFrom(m_homeTracks, idx);
                });
        installCardMenu(m_homeTracksRail);
        leaveWheelToPage(m_homeTracksRail);
        v->addWidget(m_homeTracksRail);
        m_homeTracksTitle->hide(); // until loadHomePicks knows
        m_homeTracksRail->hide();
    }

    // --- Your Playlists horizontal rail ---
    // Same icon-card style as the Playlists page; activating one opens it.
    {
        auto *sectionLabel = new QLabel(tr("Your Playlists"));
        QFont sf = sectionLabel->font();
        sf.setPointSize(sf.pointSize() + 2);
        sf.setBold(true);
        sectionLabel->setFont(sf);
        v->addWidget(sectionLabel);

        m_homePlaylistsRail = new QListWidget;
        m_homePlaylistsRail->setAccessibleName(tr("Your Playlists"));
        m_homePlaylistsRail->setViewMode(QListView::IconMode);
        m_homePlaylistsRail->setFlow(QListView::LeftToRight);
        m_homePlaylistsRail->setWrapping(false);
        m_homePlaylistsRail->setIconSize(QSize(110, 110));
        m_homePlaylistsRail->setGridSize(QSize(142, 168));
        m_homePlaylistsRail->setResizeMode(QListView::Fixed);
        m_homePlaylistsRail->setMovement(QListView::Static);
        m_homePlaylistsRail->setWordWrap(true);
        m_homePlaylistsRail->setFixedHeight(192);
        m_homePlaylistsRail->setVerticalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        m_homePlaylistsRail->setHorizontalScrollBarPolicy(Qt::ScrollBarAsNeeded);
        connect(m_homePlaylistsRail, &QListWidget::itemActivated, this,
                [this](QListWidgetItem *it) {
                    const int idx = it->data(Qt::UserRole).toInt();
                    if (idx >= 0 && idx < m_homePlaylists.size())
                        openPlaylist(m_homePlaylists[idx]);
                });
        installCardMenu(m_homePlaylistsRail);
        leaveWheelToPage(m_homePlaylistsRail);
        v->addWidget(m_homePlaylistsRail);
    }

    v->addStretch(1);
    scroll->setWidget(w);
    return scroll;
}

Track MainWindow::trackOf(const QJsonObject &o) { return parseTrack(o); }

// Load Home data from DZHomeJSON off the GUI thread, then populate the two rails.
// The greeting label is also refreshed for the current time of day on each visit.
void MainWindow::loadHome() {
    if (!m_loggedIn)
        return;
    // Refresh the greeting in case the time of day has changed since construction.
    if (m_homeGreeting) {
        const int h = QTime::currentTime().hour();
        m_homeGreeting->setText(h < 12 ? tr("Good morning")
                              : h < 18 ? tr("Good afternoon")
                                       : tr("Good evening"));
    }
    refreshHomeResume();
    loadHomePicks();
    statusBar()->showMessage(tr("Loading…"));
    const int lgen = m_listenerGen;
    QtConcurrent::run([this, lgen] {
        const QByteArray j = takeJson(DZHomeJSON());
        QMetaObject::invokeMethod(this, [this, j, lgen] {
            if (outdated(lgen))
                return;
            const QJsonObject obj = QJsonDocument::fromJson(j).object();
            if (jsonFailed(j) || (obj.value(QStringLiteral("topTracks")).toArray().isEmpty() &&
                                  obj.value(QStringLiteral("topAlbums")).toArray().isEmpty() &&
                                  obj.value(QStringLiteral("playlists")).toArray().isEmpty())) {
                showFailed(m_homeFailed, m_homeTracks.isEmpty() && m_homePlaylists.isEmpty() &&
                                             m_homePicksShown.isEmpty());
                return;
            }
            m_homeFailed->hide();

            // Top Tracks rail — play on activate (reuses playFrom + cover-art path).
            m_homeTracks.clear();
            for (const QJsonValue &v : obj.value("topTracks").toArray())
                m_homeTracks.push_back(parseTrack(v.toObject()));
            m_homeTracksRail->clear();
            if (m_homeTracks.isEmpty()) {
                m_homeTracksRail->addItem(
                    new QListWidgetItem(tr("No tracks available.")));
            } else {
                for (int i = 0; i < m_homeTracks.size(); ++i) {
                    const Track &t = m_homeTracks[i];
                    auto *it = addCard(m_homeTracksRail, t.name + "\n" + t.artistLine, t.artworkUrl);
                    it->setData(Qt::UserRole, i);
                    tagCard(it, QStringLiteral("track"), t.id, t.name);
                }
            }

            // Your Playlists rail — open on activate (reuses openPlaylist path).
            m_homePlaylists.clear();
            for (const QJsonValue &v : obj.value("playlists").toArray())
                m_homePlaylists.push_back(parsePlaylist(v.toObject()));
            m_homePlaylistsRail->clear();
            if (m_homePlaylists.isEmpty()) {
                m_homePlaylistsRail->addItem(
                    new QListWidgetItem(tr("No playlists available.")));
            } else {
                for (int i = 0; i < m_homePlaylists.size(); ++i) {
                    const Playlist &p = m_homePlaylists[i];
                    auto *it = addCard(m_homePlaylistsRail, p.name + "\n" + p.owner, p.artworkUrl);
                    it->setData(Qt::UserRole, i);
                }
            }

            // Not over a sentence about the login or the profile.
            if (statusBar()->currentMessage() == tr("Loading…"))
                statusBar()->showMessage(tr("Home"), 3000);
        }, Qt::QueuedConnection);
    });
}

QTableWidget *MainWindow::makeTrackTable(const QString &name) {
    auto *t = new TrackTable;
    t->setAccessibleName(name);
    t->setHorizontalHeaderLabels({tr("Title"), tr("Artist"), tr("Album"), tr("Duration")});
    return t;
}

QWidget *MainWindow::buildTracksPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);

    auto *head = new QHBoxLayout;
    m_tracksBack = backButton();
    m_tracksBack->setVisible(false);
    connect(m_tracksBack, &QToolButton::clicked, this, &MainWindow::goBack);
    head->addWidget(m_tracksBack);
    m_tracksHeader = new ElidedLabel(tr("Liked Songs"));
    QFont f = m_tracksHeader->font();
    f.setPointSize(f.pointSize() + 6);
    f.setBold(true);
    m_tracksHeader->setFont(f);
    head->addWidget(m_tracksHeader, 1);
    m_addAlbumBtn = iconButton(theme::icon({"list-add"}), tr("Add album to playlist…"));
    m_addAlbumBtn->hide();
    connect(m_addAlbumBtn, &QToolButton::clicked, this, [this] {
        if (!m_currentAlbumId.isEmpty())
            pickPlaylist(m_currentAlbumName, {{"album", m_currentAlbumId}});
    });
    head->addWidget(m_addAlbumBtn);
    // "Download album"/"Download playlist" — visible only while an album or a
    // playlist is displayed (see updateListDownloadButton), premium-gated like
    // the single-track download.
    m_downloadListBtn = new QPushButton(tr("Download album"));
    m_downloadListBtn->setVisible(false);
    connect(m_downloadListBtn, &QPushButton::clicked, this,
            &MainWindow::downloadCurrentList);
    head->addWidget(m_downloadListBtn);
    m_saveList = iconButton(theme::icon({"cloud-download", "folder-download"}), tr("Save offline…"));
    m_saveList->setVisible(false);
    connect(m_saveList, &QToolButton::clicked, this, [this] { openOfflineShelf(true); });
    head->addWidget(m_saveList);
    m_copyListBtn = iconButton(theme::icon({"edit-copy"}), tr("Copy link"));
    m_copyListBtn->setVisible(false);
    connect(m_copyListBtn, &QToolButton::clicked, this, [this] {
        if (!m_currentAlbumId.isEmpty())
            copyPage(QStringLiteral("album"), m_currentAlbumId);
        else if (!m_currentPlaylistId.isEmpty())
            copyPage(QStringLiteral("playlist"), m_currentPlaylistId);
    });
    head->addWidget(m_copyListBtn);
    v->addLayout(head);
    m_albumLine = new AlbumLine;
    m_albumLine->setVisible(false);
    connect(m_albumLine, &AlbumLine::artistKnown, this, [this](const QString &name) {
        if (!name.isEmpty() && m_tracksHeader->text() == m_currentAlbumName) // opened from a song
            m_tracksHeader->setText(m_currentAlbumName + "   ·   " + name);
    });
    v->addWidget(m_albumLine);
    v->addWidget(m_tracksFailed = failedLabel(tr("Couldn't load this list")));

    m_trackTable = makeTrackTable(tr("Tracks"));
    // cellActivated fires on Enter + (single/double)-click per the KDE setting.
    connect(m_trackTable, &QTableWidget::cellActivated, this,
            [this](int row, int) { playFrom(m_tableTracks, row); });
    installTrackMenu(m_trackTable, &m_tableTracks);
    v->addWidget(m_trackTable, 1);
    return w;
}

QWidget *MainWindow::buildPlaylistsPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);

    auto *head = new QHBoxLayout;
    auto *title = new QLabel(tr("Library"));
    QFont f = title->font();
    f.setPointSize(f.pointSize() + 6);
    f.setBold(true);
    title->setFont(f);
    head->addWidget(title);
    head->addStretch(1);
    auto *editBtn = new QPushButton(tr("Edit Playlist…"));
    editBtn->hide();
    head->addWidget(editBtn);
    auto *newBtn = new QPushButton(theme::icon({"list-add"}), tr("New Playlist"));
    connect(newBtn, &QPushButton::clicked, this, [this] { showPlaylistForm(); });
    head->addWidget(newBtn);
    v->addLayout(head);

    m_shelves = new QTabBar;
    m_shelves->setDocumentMode(true); // like listTabs()
    m_shelves->setExpanding(false);
    m_shelves->addTab(tr("Albums"));
    m_shelves->addTab(tr("Playlists"));
    m_shelves->addTab(tr("Artists"));
    m_shelves->setCurrentIndex(1);
    auto *tabs = new QHBoxLayout;
    tabs->addWidget(m_shelves, 1);
    auto *offline = new QPushButton(tr("Offline collections"));
    connect(offline, &QPushButton::clicked, this, [this] { openOfflineShelf(); });
    tabs->addWidget(offline);
    v->addLayout(tabs);
    connect(m_shelves, &QTabBar::currentChanged, this, &MainWindow::renderLibrary);
    m_shelfStatus = new QLabel;
    m_retryShelf = new QPushButton(tr("Retry"));
    connect(m_retryShelf, &QPushButton::clicked, this, &MainWindow::loadPlaylists);
    auto *actions = new QHBoxLayout;
    actions->addWidget(m_shelfStatus, 1);
    actions->addWidget(m_retryShelf);
    v->addLayout(actions);
    m_playlistGrid = coverGrid(tr("Library"), 120);
    installLibraryAction(m_playlistGrid, head);
    auto selectedPlaylist = [this]() -> Playlist {
        const auto *tile = m_playlistGrid->currentItem();
        if (!tile || m_shelves->currentIndex() != 1) return {};
        return m_playlists.value(tile->data(Qt::UserRole).toInt());
    };
    connect(m_playlistGrid, &QListWidget::currentItemChanged, this, [this, editBtn, selectedPlaylist] {
        editBtn->setVisible(owns(selectedPlaylist()));
    });
    connect(editBtn, &QPushButton::clicked, this, [this, selectedPlaylist] {
        const auto p = selectedPlaylist();
        if (owns(p)) showPlaylistForm(p);
    });
    connect(m_playlistGrid, &QListWidget::itemActivated, this, [this](QListWidgetItem *it) {
        const int idx = it->data(Qt::UserRole).toInt();
        if (idx < 0) return;
        const int tab = m_shelves->currentIndex();
        if (tab == 0 && idx < m_savedAlbums.size()) openAlbum(m_savedAlbums[idx]);
        if (tab == 1 && idx < m_playlists.size()) openPlaylist(m_playlists[idx]);
        if (tab == 2 && idx < m_followedArtists.size()) openArtist(m_followedArtists[idx].id);
    });
    m_playlistGrid->setContextMenuPolicy(Qt::CustomContextMenu);
    connect(m_playlistGrid, &QWidget::customContextMenuRequested, this, [this](const QPoint &pos) {
        auto *it = m_playlistGrid->itemAt(pos);
        if (!it || m_shelves->currentIndex() != 1) return showCardMenu(m_playlistGrid, pos);
        const int idx = it->data(Qt::UserRole).toInt();
        if (idx < 0 || idx >= m_playlists.size()) return;
        const Playlist p = m_playlists[idx];
        const int listener = m_listenerGen;
        QMenu menu(this);
        auto *open = menu.addAction(tr("Open"));
        auto *edit = owns(p) ? menu.addAction(tr("Edit Playlist…")) : nullptr;
        auto *del = owns(p) ? menu.addAction(tr("Delete…")) : nullptr;
        QAction *copy = addCopyAction(&menu, QStringLiteral("playlist"), p.id);
        auto *chosen = menu.exec(m_playlistGrid->viewport()->mapToGlobal(pos));
        if (!chosen || listener != m_listenerGen || m_profileSwitching) return;
        if (chosen == open) openPlaylist(p);
        else if (copy && chosen == copy) copyPage(QStringLiteral("playlist"), p.id);
        else if (chosen == edit) showPlaylistForm(p);
        else if (chosen == del) deletePlaylist(p);
    });
    v->addWidget(m_playlistGrid, 1);
    return w;
}

// ---- transport bar --------------------------------------------------------

QWidget *MainWindow::buildTransport() {
    auto *bar = new TransportBar;
    auto *h = bar->row();

    m_cover = new QLabel;
    m_cover->setFixedSize(56, 56);
    m_cover->setScaledContents(true);
    m_cover->setPixmap(placeholderPix(56));
    h->addWidget(m_cover);

    // Small "E" badge — visible only when the current track is flagged explicit.
    m_explicitBadge = makeBadge(QStringLiteral("E"));
    m_explicitBadge->setAccessibleName(tr("Explicit"));
    m_explicitBadge->setToolTip(tr("Explicit"));
    h->addWidget(m_explicitBadge);

    // "Preview" badge — visible only while the engine is streaming a 30-second
    // preview instead of the full track (polled from DZIsPreview in tick()).
    m_previewBadge = makeBadge(tr("Preview"));
    h->addWidget(m_previewBadge);

    // "Offline" badge — visible only when the current track is saved for offline
    // playback (its id is in m_offlineIds; see refreshOfflineIndicators).
    m_offlineBadge = makeBadge(tr("Offline"));
    h->addWidget(m_offlineBadge);

    m_nowPlaying = new ElidedLabel(tr("Not playing"));
    // Right-click the now-playing title: its album, its details, save it for offline.
    m_nowPlaying->setContextMenuPolicy(Qt::CustomContextMenu);
    connect(m_nowPlaying, &QWidget::customContextMenuRequested, this,
            [this](const QPoint &pos) {
                if (!m_hasCurrent || m_current.id.isEmpty())
                    return;
                const QString linkKind = m_currentIsEpisode
                    ? QStringLiteral("episode") : QStringLiteral("track");
                QMenu menu(this);
                if (!m_currentIsEpisode) {
                    addDetailActions(menu, m_current);
                    menu.addSeparator();
                }
                QAction *copy = addCopyAction(&menu, linkKind, m_current.id);
                QAction *off = nullptr;
                if (!m_currentIsEpisode) {
                    off = menu.addAction(tr("Download for offline"));
                    if (m_offlineIds.contains(m_current.id)) {
                        off->setEnabled(false);
                        off->setText(tr("Available offline"));
                    } else if (!m_premium) {
                        off->setEnabled(false);
                        off->setToolTip(tr("Requires a paid Deezer plan"));
                        menu.setToolTipsVisible(true);
                    }
                }
                if (!copy && !off)
                    return;
                QAction *chosen = menu.exec(m_nowPlaying->mapToGlobal(pos));
                if (copy && chosen == copy)
                    copyPage(linkKind, m_current.id);
                else if (off && chosen == off && off->isEnabled())
                    downloadForOffline(m_current);
            });
    h->addWidget(m_nowPlaying);

    // Lyrics / Artist detail for the current track, sitting next to its title.
    auto *lyricsBtn = iconButton(
        theme::icon({"view-media-lyrics", "view-media-lyrics-symbolic", "text-x-generic"}),
        tr("Lyrics"));
    connect(lyricsBtn, &QToolButton::clicked, this, &MainWindow::openLyrics);
    h->addWidget(lyricsBtn);

    auto *artistBtn = iconButton(theme::icon({"view-media-artist", "im-user", "user"}),
                                 tr("Artist"));
    connect(artistBtn, &QToolButton::clicked, this, &MainWindow::openArtistForCurrent);
    h->addWidget(artistBtn);

    // Heart toggle: like/unlike the current track (DZSetLibraryFavorite).
    m_likeBtn = iconButton(
        theme::icon({"love", "emblem-favorite", "starred"}), tr("Like"));
    m_likeBtn->setCheckable(true);
    connect(m_likeBtn, &QToolButton::clicked, this, &MainWindow::toggleLikeCurrent);
    setLikeButton(false);
    h->addWidget(m_likeBtn);

    m_speedBtn = iconButton({}, tr("Playback speed"));
    m_speedBtn->setToolButtonStyle(Qt::ToolButtonTextOnly);
    m_speedBtn->setPopupMode(QToolButton::InstantPopup);
    m_speedBtn->setMenu(speedMenu());
    m_speedBtn->hide();
    h->addWidget(m_speedBtn);

    m_prevBtn = iconButton(style()->standardIcon(QStyle::SP_MediaSkipBackward), tr("Previous"));
    m_playBtn = iconButton(style()->standardIcon(QStyle::SP_MediaPlay), tr("Play"));
    m_nextBtn = iconButton(style()->standardIcon(QStyle::SP_MediaSkipForward), tr("Next"));
    connect(m_prevBtn, &QToolButton::clicked, this, &MainWindow::skipBack);
    connect(m_playBtn, &QToolButton::clicked, this, &MainWindow::togglePause);
    connect(m_nextBtn, &QToolButton::clicked, this, &MainWindow::skipForward);
    auto *controls = leftToRightRow();
    controls->layout()->addWidget(m_prevBtn);
    controls->layout()->addWidget(m_playBtn);
    controls->layout()->addWidget(m_nextBtn);
    h->addWidget(controls);

    auto *timeline = leftToRightRow();
    auto *tl = static_cast<QHBoxLayout *>(timeline->layout());
    h->addWidget(timeline);
    m_posLabel = new QLabel("0:00");
    tl->addWidget(m_posLabel);
    // Counts in seconds, not in the engine's milliseconds: the value is what a
    // screen reader speaks and what one arrow key press moves.
    m_seek = new QSlider(Qt::Horizontal);
    m_seek->setAccessibleName(tr("Playback position"));
    m_seek->setRange(0, 1);
    m_seek->setSingleStep(5);
    m_seek->setPageStep(30);
    // Click anywhere on the groove to jump straight there (drag still seeks via
    // the sliderPressed/Released handlers below). Parented to the slider so the
    // proxy style is destroyed with it.
    auto *seekStyle = new DirectJumpSliderStyle;
    seekStyle->setParent(m_seek);
    m_seek->setStyle(seekStyle);
    tl->addWidget(m_seek, 1);
    m_durLabel = new QLabel("0:00");
    tl->addWidget(m_durLabel);

    auto seekTo = [this](qint64 pos) {
        // DZSeek is a blocking HTTP request when routed to a Connect device.
        QtConcurrent::run([pos] { DZSeek(pos); });
        if (m_mpris)
            m_mpris->notifySeeked(pos); // discontinuous jump
    };
    connect(m_seek, &QSlider::sliderPressed, this, [this] { m_seeking = true; });
    connect(m_seek, &QSlider::sliderReleased, this, [this, seekTo] {
        m_seeking = false;
        seekTo(m_seek->value() * qint64(1000));
    });
    // Arrow, Page and Home/End keys. SliderMove is the mouse, handled above. A
    // held key repeats: seek once it settles, as with a drag. One request per
    // repeat could also reach a Connect device out of order.
    auto *keySeek = new QTimer(m_seek);
    keySeek->setSingleShot(true);
    keySeek->setInterval(250);
    connect(keySeek, &QTimer::timeout, this, [this, seekTo] {
        if (m_seek->isSliderDown())
            return; // a drag took over; its release seeks
        m_seeking = false;
        seekTo(m_seek->value() * qint64(1000));
    });
    connect(m_seek, &QSlider::actionTriggered, this, [this, keySeek](int action) {
        if (action != QAbstractSlider::SliderNoAction && action != QAbstractSlider::SliderMove) {
            m_seeking = true; // keeps tick() from moving the handle back meanwhile
            keySeek->start();
        }
    });
    connect(m_seek, &QSlider::valueChanged, this, [this](int v) {
        if (m_seeking)
            m_posLabel->setText(timeText(v * qint64(1000)));
    });

    m_shuffleBtn = iconButton(theme::icon({"media-playlist-shuffle"}), tr("Shuffle"));
    m_shuffleBtn->setCheckable(true);
    connect(m_shuffleBtn, &QToolButton::toggled, this, [this](bool on) {
        m_shuffle = on;
        QtConcurrent::run([on] { DZSetShuffle(on ? 1 : 0); });
    });
    h->addWidget(m_shuffleBtn);

    m_repeatBtn = iconButton(theme::icon({"media-playlist-repeat"}), tr("Repeat: off"));
    m_repeatBtn->setCheckable(true);
    connect(m_repeatBtn, &QToolButton::clicked, this, [this] {
        // Click cycles off -> all -> one; paint the new state and command the
        // engine. tick() reconciles the button back to engine truth afterwards.
        applyRepeatButton((m_repeat + 1) % 3);
        const int mode = m_repeat;
        QtConcurrent::run([mode] { DZSetRepeat(mode); });
    });
    h->addWidget(m_repeatBtn);

    // OpenDeezer Connect: cast playback to another OpenDeezer device on the LAN.
    m_connectBtn = iconButton(theme::icon({"network-wireless", "video-display"}),
                              tr("Connect to a device"));
    m_connectBtn->setCheckable(true); // on while playback is routed elsewhere
    connect(m_connectBtn, &QToolButton::clicked, this, [this] {
        m_connectBtn->setChecked(!m_castAddr.isEmpty()); // a click opens the picker, no more
        openConnectPicker();
    });
    h->addWidget(m_connectBtn);

    // Up-Next: show/hide the queue editor dock. Mirrors (and drives) the dock's
    // own toggle action so the button's checked state tracks visibility.
    if (m_queueDock) {
        auto *queueBtn = iconButton(
            theme::icon({"view-media-playlist", "media-playlist-normal", "format-list-unordered"}),
            tr("Up Next"));
        queueBtn->setCheckable(true);
        queueBtn->setChecked(m_queueDock->isVisible());
        connect(queueBtn, &QToolButton::clicked, this,
                [this] { m_queueDock->setVisible(!m_queueDock->isVisible()); });
        // Keep the button in sync when the dock is closed via its own title-bar X
        // or the View menu.
        connect(m_queueDock->toggleViewAction(), &QAction::toggled, queueBtn,
                &QToolButton::setChecked);
        h->addWidget(queueBtn);
    }

    auto *volLabel = new QLabel;
    volLabel->setPixmap(QIcon::fromTheme(QStringLiteral("audio-volume-high")).pixmap(16, 16));
    volLabel->setToolTip(tr("Volume"));
    h->addWidget(volLabel);
    m_vol = new QSlider(Qt::Horizontal);
    m_vol->setRange(0, 100);
    m_vol->setValue(100);
    m_vol->setFixedWidth(110);
    m_vol->setSingleStep(5);
    m_vol->setAccessibleName(tr("Volume"));
    connect(m_vol, &QSlider::valueChanged, this, &MainWindow::setVolume);
    h->addWidget(m_vol);

    bar->setParts(m_nowPlaying, timeline, {lyricsBtn, artistBtn, m_connectBtn, volLabel, m_vol});
    return bar;
}

// ---- login ----------------------------------------------------------------

// The wallet may ask for its password before it hands out the login: not on the GUI
// thread.
void MainWindow::startLogin() {
    QtConcurrent::run([this] {
        // A login typed meanwhile needs a thread, and this may be the only one of the pool.
        QThreadPool::globalInstance()->releaseThread();
        const QByteArray ab = takeJson(DZLoadARL());
        QThreadPool::globalInstance()->reserveThread();
        const bool refused = DZLoginRefused();
        QMetaObject::invokeMethod(this, [this, ab, refused] {
            if (m_loggedIn)
                return; // logged in: with another login, typed meanwhile
            if (m_loginOpen)
                m_savedArl = ab; // for whoever closes the dialog again
            else if (!ab.isEmpty())
                loginWith(ab);
            else // offer the webview / manual-entry login dialog
                promptLogin(refused ? tr("Your saved login could not be read: the system's "
                                         "wallet may be locked.")
                                    : QString());
        }, Qt::QueuedConnection);
    });
}

// An answer that is not for who is on screen. The engine gets the next listener before the
// window does, and what it answers in between is theirs.
bool MainWindow::outdated(int listener) const {
    return listener != m_listenerGen || !stillFor(m_listenerKey);
}

void MainWindow::loginWith(const QByteArray &ab) {
    if (std::exchange(m_signingIn, true))
        return; // Retry was pressed twice
    // The engine forgets who listened offline as soon as it signs in again.
    emit listenerChanging();
    closeOfflineShelf();
    m_coldOwner.clear();
    if (m_offlineRetryLists) m_offlineRetryLists->hide();
    // DZInit blocks on the network — never on the GUI thread.
    QtConcurrent::run([this, ab] {
        const int ok = DZInit(cstr(ab));
        // Plan + entitlements (cheap cached read once logged in).
        QByteArray acct;
        if (ok)
            acct = takeJson(DZAccountJSON());
        const QByteArray cold = !ok && DZOfflineMode() ? takeJson(DZOfflineListenerKey()) : QByteArray();
        QMetaObject::invokeMethod(this, [this, ok, acct, cold] {
            m_signingIn = false;
            if (m_loggedIn) { // with another login, typed meanwhile
                if (ok && takeJson(DZListenerKey()) != m_listenerKey) {
                    clearListenerUI();
                    finishLogin(acct);
                }
            } else if (ok) {
                finishLogin(acct);
            } else if (DZLoginErrorKind() == 2) {
                // The machine is offline — the stored ARL may well be fine, so
                // don't push the user to re-authenticate. Show a blocking
                // No-Internet page whose Retry re-runs this login.
                m_coldOwner = cold;
                showNoInternet();
            } else {
                // The stored ARL is stale — fall back to the login dialog so the
                // user can re-authenticate without editing files by hand.
                statusBar()->showMessage(tr("Session expired — sign in again"), 4000);
                if (!m_loginOpen) // from the menu, meanwhile
                    promptLogin();
            }
        }, Qt::QueuedConnection);
    });
}

// Show the Deezer login dialog (embedded webview with automatic arl capture, or
// manual ARL entry). The dialog verifies + persists the ARL with DZInit itself,
// so on Accepted the engine is already logged in; we just bring the app up.
void MainWindow::promptLogin(const QString &why) {
    if (m_loggedIn && m_hasPlayed)
        DZSessionSave();
    statusBar()->showMessage(tr("Log in to continue"));
    LoginDialog dlg(this);
    if (!why.isEmpty())
        dlg.showError(why);
    m_loginOpen = true;
    const bool accepted = dlg.exec() == QDialog::Accepted;
    m_loginOpen = false;
    const QByteArray saved = std::exchange(m_savedArl, {});
    if (accepted) {
        if (m_loggedIn) // before, or while the dialog was open
            clearListenerUI();
        finishLogin(takeJson(DZAccountJSON()));
    } else if (!saved.isEmpty()) {
        loginWith(saved);
    } else {
        statusBar()->showMessage(m_loggedIn ? QString() : tr("Not logged in"));
        if (!m_loggedIn && m_offlineRetryLists) { // a login tried in the dialog may have changed it
            m_coldOwner = DZOfflineMode() ? takeJson(DZOfflineListenerKey()) : QByteArray();
            m_offlineRetryLists->setVisible(!m_coldOwner.isEmpty());
        }
    }
}

// Clear every listener-specific UI list, queue, badge and now-playing widget so
// a profile or account switch never exposes the outgoing listener's state.
void MainWindow::clearListenerUI() {
    emit listenerChanging();
    ++m_listenerGen;
    closeOfflineShelf();
    m_offlineIds.clear();
    m_listCover.clear();
    m_cacheVersion = -1;
    refreshOfflineIndicators();
    m_coldOwner.clear();
    m_offlineTracks.clear();
    if (m_offlineList) m_offlineList->clear();
    m_flowPage->dismiss();
    m_flowPage->retire();
    if (m_playlistForm) m_playlistForm->done(QDialog::Rejected);
    m_profileSwitching = false; // a login can overtake a switch
    m_autoplayBusy = false;
    delete m_autoplayOffer;
    m_castEditInFlight = false;
    m_castQueue.clear();
    m_castQueueIndex = -1;
    ++m_libraryRequest;
    m_listenerKey.clear();
    m_libraryUser.clear();
    m_pendingLikes.clear();
    m_libraryBusy = false;
    m_reloadLibrary = false;
    m_library = {};
    m_savedAlbums.clear();
    m_followedArtists.clear();
    m_searchTracks.clear();
    m_searchTrackTable->setRowCount(0);
    m_chartsTracks.clear();
    m_chartsTrackTable->setRowCount(0);
    m_chartsResults->clear();
    m_chartsAlbums.clear();
    m_chartsArtists.clear();
    m_chartsPlaylists.clear();
    m_artistTopTracks.clear();
    m_artistTopTable->setRowCount(0);
    for (int type = 0; type < kReleaseTypes; ++type)
        setReleases(type, {});
    m_artistRelated.clear();
    m_artistRelatedGrid->clear();
    m_artistName->clear();
    m_artistFans->clear();
    m_artistAvatar->clear();
    if (m_connectScan) {
        DZCancelDeviceScan(m_connectScan);
        m_connectScan = 0;
        if (m_connectBtn)
            m_connectBtn->setEnabled(true);
        statusBar()->clearMessage();
    }
    ++m_mixGen;
    ++m_listGen;
    ++m_playGen;
    ++m_lyricsGen;
    m_queue.clear();
    m_queueIndex = -1;
    m_current = Track{};
    m_hasCurrent = false;
    m_hasPlayed = false;
    m_episodeStarting = false;
    m_currentIsEpisode = false;
    m_likedIds.clear();
    m_tableTracks.clear();
    m_playlists.clear();
    m_homeTracks.clear();
    m_homePlaylists.clear();
    m_historyTracks.clear();
    m_statsTrackList.clear();
    m_currentPlaylistId.clear();
    m_currentPlaylistName.clear();
    m_currentPlaylistCanEdit = m_canMove = false;
    m_currentAlbumId.clear();
    m_currentAlbumName.clear();
    m_albumLine->showAlbum({});
    m_currentArtistId.clear();
    ++m_gridRequest;
    ++m_episodeRequest;
    ++m_shelfRequest;
    m_podcastSaving = m_reloadPodcasts = m_latestEpisodes = false;
    m_shelfLoading = m_episodeLoading = false;
    m_feedMissing = 0;
    m_savedShows = true;
    m_podcastShelf = {};
    m_activeEpisodeId.clear();
    m_openShow = {};
    m_podcasts.clear();
    m_episodes.clear();
    m_podcastSearchEdit->clear();
    m_podcastTitle->clear();
    m_podcastGrid->clear();
    m_episodeList->clear();
    m_feedNotice->clear();
    m_feedNotice->hide();
    m_podcastsFailed->hide();
    m_episodesFailed->hide();
    m_followShow->setEnabled(false);
    m_markEpisode->setEnabled(false);
    m_currentPodcastId.clear();
    m_currentPodcastName.clear();
    ++m_searchGen; // a link or search still in flight belongs to the listener who left
    updateListDownloadButton();
    if (m_resumeCard)
        m_resumeCard->setVisible(false);
    if (m_resumeDetail)
        m_resumeDetail->clear();
    if (m_nowPlaying)
        m_nowPlaying->setText(tr("Not playing"));
    if (m_mpris) // the desktop's media controls show the song, too
        m_mpris->updateMetadata({}, {}, {}, {}, 0, {});
    if (m_cover)
        m_cover->setPixmap(placeholderPix(56));
    if (m_explicitBadge)
        m_explicitBadge->setVisible(false);
    if (m_previewBadge)
        m_previewBadge->setVisible(false);
    if (m_offlineBadge)
        m_offlineBadge->setVisible(false);
    if (m_seek) {
        m_seek->setRange(0, 1);
        m_seek->setValue(0);
    }
    if (m_posLabel)
        m_posLabel->setText(QStringLiteral("0:00"));
    if (m_durLabel)
        m_durLabel->setText(QStringLiteral("0:00"));
    if (m_trackTable)
        m_trackTable->setRowCount(0);
    if (m_playlistGrid)
        m_playlistGrid->clear();
    if (m_homeTracksRail)
        m_homeTracksRail->clear();
    if (m_homePlaylistsRail)
        m_homePlaylistsRail->clear();
    if (m_homePicks) {
        m_homePicksRead.invalidate();
        showHomePicks({});
    }
    m_homeFailed->hide();
    m_explore = {};
    for (QListWidget *grid : m_exploreGrids)
        grid->clear();
    m_exploreFailed->hide();
    if (m_searchEdit)
        m_searchEdit->clear(); // and with it the results
    if (m_historyTable)
        m_historyTable->setRowCount(0);
    if (m_statsTopTracks)
        m_statsTopTracks->clear();
    if (m_statsTopArtists)
        m_statsTopArtists->clear();
    if (m_statsTotal)
        m_statsTotal->clear();
    m_lyricsShownId.clear();
    m_lyricsRequestedId.clear();
    m_lyricsTimes.clear();
    m_lyricsActiveRow = -1;
    m_lyricsIsSynced = false;
    if (m_lyricsTitle)
        m_lyricsTitle->clear();
    if (m_lyricsList)
        m_lyricsList->clear();
    refreshLikeButton();
    refreshQueuePanel();
}

// Fetch the active listener's saved session from DZSessionJSON and update the
// on-demand Resume card on Home. Never resumes automatically, and never reads
// legacy resume.json.
void MainWindow::refreshHomeResume() {
    if (!m_loggedIn || !m_resumeCard || !m_resumeDetail || !m_resumeBtn)
        return;
    const int lgen = m_listenerGen;
    QtConcurrent::run([this, lgen] {
        const QByteArray j = takeJson(DZSessionJSON());
        QMetaObject::invokeMethod(this, [this, j, lgen] {
            if (outdated(lgen) || !m_resumeCard)
                return;
            const QJsonObject obj = QJsonDocument::fromJson(j).object();
            const QJsonArray arr = obj.value("tracks").toArray();
            const int idx = obj.value("index").toInt(-1);
            const qint64 posMs = static_cast<qint64>(obj.value("positionMs").toDouble());
            if (arr.isEmpty() || idx < 0 || idx >= arr.size() || m_hasPlayed) {
                m_resumeCard->setVisible(false);
                return;
            }
            const Track cur = parseTrack(arr.at(idx).toObject());
            QString summary = cur.name;
            if (!cur.artistLine.isEmpty())
                summary += QStringLiteral(" · ") + cur.artistLine;
            if (posMs > 0)
                summary += QStringLiteral(" — ") + timeText(posMs);
            summary += QStringLiteral(" (") + tr("%n track(s)", "", int(arr.size())) + QStringLiteral(")");
            m_resumeDetail->setText(summary);
            m_resumeBtn->setAccessibleDescription(summary);
            m_resumeBtn->setEnabled(true);
            m_resumeCard->setVisible(true);
        }, Qt::QueuedConnection);
    });
}

// Restore the listener's saved queue, current track and playback position via
// DZSessionResumeFor, then adopt the engine queue into the KDE UI.
void MainWindow::resumeSavedSession() {
    if (!m_loggedIn || m_profileSwitching)
        return;
    ++m_mixGen;
    if (m_resumeBtn)
        m_resumeBtn->setEnabled(false);
    statusBar()->showMessage(tr("Resuming session…"));
    const int lgen = m_listenerGen;
    QtConcurrent::run([this, lgen, owner = m_listenerKey] {
        const int ok = DZSessionResumeFor(cstr(owner));
        QByteArray qJson;
        qint64 posMs = 0;
        if (ok) {
            qJson = takeJson(DZQueueJSON());
            posMs = DZPositionMS();
        }
        QMetaObject::invokeMethod(this, [this, ok, qJson, posMs, lgen] {
            if (lgen != m_listenerGen)
                return;
            if (m_resumeBtn)
                m_resumeBtn->setEnabled(true);
            if (!ok) {
                statusBar()->showMessage(tr("Couldn't resume session"), 4000);
                return;
            }
            int idx = -1;
            const QVector<Track> q = parseQueue(qJson, &idx);
            if (q.isEmpty()) {
                statusBar()->showMessage(tr("Couldn't resume session"), 4000);
                return;
            }
            if (idx < 0 || idx >= q.size())
                idx = 0;
            m_flowPage->retire();
            m_queue = q;
            m_queueIndex = idx;
            m_current = m_queue[m_queueIndex];
            m_hasCurrent = true;
            m_hasPlayed = true;
            m_episodeStarting = false;
            m_currentIsEpisode = false;
            setNowPlaying(m_current);
            m_seek->setRange(0, seekSeconds(m_current.durationMs));
            m_seek->setValue(static_cast<int>(posMs / 1000));
            m_posLabel->setText(timeText(posMs));
            m_durLabel->setText(timeText(m_current.durationMs));
            if (m_resumeCard)
                m_resumeCard->setVisible(false);
            preloadNext();
            refreshQueuePanel();
            statusBar()->showMessage(tr("Session resumed"), 3000);
        }, Qt::QueuedConnection);
    });
}

// Deezer Family profile picker (File -> Switch profile…). Fetches profiles off
// the GUI thread and opens a modal picker showing the Kids / Current flags.
void MainWindow::openProfilePicker() {
    if (!m_loggedIn || m_profileSwitching)
        return;
    statusBar()->showMessage(tr("Loading profiles…"));
    const int lgen = m_listenerGen;
    QtConcurrent::run([this, lgen] {
        const QVector<FamilyProfile> profiles = parseProfiles(takeJson(DZProfilesJSON()));
        QMetaObject::invokeMethod(this, [this, profiles, lgen] {
            if (outdated(lgen))
                return;
            statusBar()->clearMessage();
            if (profiles.size() < 2) {
                QMessageBox::information(
                    this, tr("Switch profile"),
                    tr("No other Family profiles are available on this account."));
                return;
            }
            showProfilePicker(profiles);
        }, Qt::QueuedConnection);
    });
}

void MainWindow::showProfilePicker(const QVector<FamilyProfile> &profiles) {
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Who's listening?"));
    dlg.setMinimumWidth(360);
    auto *v = new QVBoxLayout(&dlg);
    auto *prompt = new QLabel(tr("Choose a Family profile:"));
    v->addWidget(prompt);

    auto *list = new QListWidget;
    list->setAccessibleName(tr("Family profiles"));
    QListWidgetItem *currentItem = nullptr;
    for (const FamilyProfile &p : profiles) {
        QStringList tags;
        if (p.current)
            tags << tr("Current");
        if (p.isKid)
            tags << tr("Kids");
        else if (p.isAdmin)
            tags << tr("Admin");
        const QString display = tags.isEmpty()
            ? p.name
            : p.name + QStringLiteral("\n") + tags.join(QStringLiteral(" · "));
        const QString accessible = tags.isEmpty()
            ? p.name
            : p.name + QStringLiteral(", ") + tags.join(QStringLiteral(", "));
        auto *it = new QListWidgetItem(display);
        it->setData(Qt::UserRole, p.userId);
        it->setData(Qt::UserRole + 1, p.name);
        it->setData(Qt::UserRole + 2, p.current);
        it->setData(Qt::AccessibleTextRole, accessible);
        if (p.current) {
            markActive(it, true);
            currentItem = it;
        }
        list->addItem(it);
    }
    if (currentItem)
        list->setCurrentItem(currentItem);
    v->addWidget(list, 1);

    connect(this, &MainWindow::listenerChanging, &dlg, &QDialog::reject);
    auto *bb = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    if (auto *okBtn = bb->button(QDialogButtonBox::Ok))
        okBtn->setAccessibleName(tr("Switch to selected profile"));
    if (auto *cancelBtn = bb->button(QDialogButtonBox::Cancel))
        cancelBtn->setAccessibleName(tr("Cancel profile switch"));
    v->addWidget(bb);
    connect(bb, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(bb, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    connect(list, &QListWidget::itemActivated, &dlg, &QDialog::accept);

    if (dlg.exec() != QDialog::Accepted)
        return;
    QListWidgetItem *sel = list->currentItem();
    if (!sel || sel->data(Qt::UserRole + 2).toBool())
        return; // current profile unchanged
    switchProfile(sel->data(Qt::UserRole).toString(),
                  sel->data(Qt::UserRole + 1).toString());
}

void MainWindow::switchProfile(const QString &userId, const QString &name) {
    if (userId.isEmpty() || m_profileSwitching)
        return;
    m_profileSwitching = true;
    ++m_gridRequest;
    ++m_episodeRequest;
    updatePodcastActions();
    emit listenerChanging();
    closeOfflineShelf();
    m_flowPage->dismiss();
    m_flowPage->retire();
    if (m_playlistForm) m_playlistForm->done(QDialog::Rejected);
    statusBar()->showMessage(tr("Switching profile…"));
    const QByteArray idb = userId.toUtf8();
    const int listener = m_listenerGen;
    QtConcurrent::run([this, idb, name, listener] {
        // DZSwitchProfile saves the outgoing session and drops playback.
        const int res = DZSwitchProfile(cstr(idb));
        QByteArray acct;
        if (res == 1 || res == 2)
            acct = takeJson(DZAccountJSON());
        QMetaObject::invokeMethod(this, [this, res, acct, name, listener] {
            if (listener != m_listenerGen)
                return; // another account has logged in meanwhile
            m_profileSwitching = false;
            if (res == 0) {
                // The podcast answers that came meanwhile were dropped.
                if (m_episodeLoading) loadEpisodes();
                else if (isOpen(7) || isOpen(8)) requestPodcastShelf();
                if (isOpen(7) && !m_savedShows && m_podcasts.isEmpty() && m_podcastsFailed->isHidden() &&
                    !m_podcastSearchEdit->text().trimmed().isEmpty())
                    runPodcastSearch();
                loadPlaylists();
                statusBar()->showMessage(tr("Couldn't switch profile"), 4000);
                QMessageBox::warning(this, tr("Switch profile"),
                                     tr("Couldn't switch to %1.").arg(name));
                return;
            }
            clearListenerUI();
            finishLogin(acct);
            if (res == 2)
                statusBar()->showMessage(
                    tr("Switched profile, but couldn't remember it for next launch."), 6000);
        }, Qt::QueuedConnection);
    });
}

// Post-login bring-up shared by the auto-login (stored ARL) and dialog paths.
// The engine is already logged in by the time this runs; acct is DZAccountJSON.
void MainWindow::finishLogin(const QByteArray &acct) {
    emit listenerChanging();
    closeOfflineShelf();
    m_coldOwner.clear();
    m_loggedIn = true;
    m_listenerKey = takeJson(DZListenerKey());
    m_libraryUser = QString::fromUtf8(takeJson(DZUserID()));
    if (m_switchProfileAction)
        m_switchProfileAction->setEnabled(true);
    applyAccount(acct);          // tier + HiFi/HQ entitlements
    // The engine now streams full standard-quality (128 kbps) tracks for Free
    // accounts too (some tracks may still be preview-only, reflected by the
    // transport badge), so both tiers bring up the same browsing/playback UI —
    // there's no longer a blocking "Premium required" gate. m_premium still gates
    // the Download action and drives the Free hint shown below.
    // Any account (re-)logged in: make sure the app UI is the visible page.
    if (m_rootStack)
        m_rootStack->setCurrentIndex(0);
    m_lastFinished = DZFinishedCount();
    m_vol->setValue(static_cast<int>(qRound(DZVolume() * 100)));
    // ReplayGain: apply the persisted preference, then mirror back the engine's
    // actual state from DZReplayGain.
    DZSetReplayGain(SettingsDialog::loadReplayGain(settingsPath()) ? 1 : 0);
    m_replayGain = (DZReplayGain() != 0);
    // Gapless / crossfade / output device: apply persisted prefs and mirror the
    // engine's actual state back into the cached fields.
    DZSetGapless(SettingsDialog::loadGapless(settingsPath()) ? 1 : 0);
    m_gapless = (DZGapless() != 0);
    DZSetCrossfadeMS(SettingsDialog::loadCrossfadeMs(settingsPath()));
    m_crossfadeMs = DZCrossfadeMS();
    const QString dev = SettingsDialog::loadOutputDevice(settingsPath());
    if (!dev.isEmpty()) {
        const QByteArray db = dev.toUtf8();
        DZSetAudioDevice(cstr(db));
    }
    applyQuality(m_quality);     // apply persisted quality (+ entitlement note)
    refreshConnectButton();      // reflect any active OpenDeezer Connect device
    seedFavorites();             // authoritative liked-ids mirror for truthful hearts
    reloadOfflineIds();          // persistent offline markers from DZCacheJSON
    if (m_queueDock) {           // reveal the Up-Next dock now that we're logged in,
        if (m_queueWanted)       // unless it was closed last time
            m_queueDock->show();
        m_queueWanted = false;
        refreshQueuePanel();
    }
    m_poll->start();
    // Qt makes the first sidebar row current when items are added (before login),
    // so setCurrentRow(0) is a no-op here and would NOT re-fire onSidebarChanged —
    // load Home explicitly now that the engine is authenticated (was: empty Home).
    m_sidebar->setCurrentRow(0);
    forgetPages();
    m_stack->setCurrentIndex(0);
    loadHome();
    const QString conn = (m_haveAccount && !m_accountName.isEmpty())
        ? m_accountName + " · " + m_accountOffer
        : tr("Connected");
    statusBar()->showMessage(conn, 4000);

    // Free tier streams at standard quality (128 kbps) — surface it unobtrusively
    // as a permanent label in the status-bar corner (the per-track preview badge
    // in the transport bar still reflects any preview-only track live). Built
    // once, then toggled per login so switching to a Premium account hides it.
    if (!m_premium) {
        if (!m_freeHint) {
            m_freeHint = new QLabel(tr("Free · standard quality (128 kbps)"));
            m_freeHint->setToolTip(tr("Deezer Free streams at standard quality "
                                      "(128 kbps). Upgrade for High and HiFi "
                                      "quality, and for downloads."));
            QFont ff = m_freeHint->font();
            ff.setPointSize(qMax(1, ff.pointSize() - 1));
            m_freeHint->setFont(ff);
            statusBar()->addPermanentWidget(m_freeHint);
        }
        m_freeHint->show();
    } else if (m_freeHint) {
        m_freeHint->hide();
    }
}

// Login failed because the machine is offline (DZLoginErrorKind() == 2). Swap
// the whole window to a blocking "No Internet" page — the live app widgets stay
// alive on stack page 0 but are unreachable until a successful retry. The Retry
// button re-runs startLogin(), which reads the stored ARL exactly as at launch
// and, on success, finishLogin() switches m_rootStack back to index 0. The only
// thing that works meanwhile is the list of cached songs under the button, when
// the engine has any to play (refreshOfflineList).
void MainWindow::showNoInternet() {
    if (m_poll)
        m_poll->stop();

    // Build the page once; on later offline retries just re-show it.
    if (!m_noInternetPage) {
        m_noInternetPage = new QWidget;
        auto *outer = new QVBoxLayout(m_noInternetPage);
        outer->addStretch(1);

        auto *title = new QLabel(tr("No Internet Connection"));
        title->setAlignment(Qt::AlignCenter);
        title->setWordWrap(true);
        QFont tf = title->font();
        tf.setPointSize(tf.pointSize() + 8);
        tf.setBold(true);
        title->setFont(tf);
        outer->addWidget(title);

        outer->addSpacing(12);

        auto *body = new QLabel(tr("Check your connection and try again."));
        body->setAlignment(Qt::AlignCenter);
        body->setWordWrap(true);
        body->setMaximumWidth(560);
        // Centre the constrained body within the page.
        auto *bodyRow = new QHBoxLayout;
        bodyRow->addStretch(1);
        bodyRow->addWidget(body, 6); // else it wraps into a narrow column
        bodyRow->addStretch(1);
        outer->addLayout(bodyRow);

        outer->addSpacing(24);

        auto *retryBtn = new QPushButton(tr("Retry"));
        connect(retryBtn, &QPushButton::clicked, this, &MainWindow::startLogin);
        auto *btnRow = new QHBoxLayout;
        btnRow->addStretch(1);
        btnRow->addWidget(retryBtn);
        m_offlineRetryLists = new QPushButton(tr("Offline collections"));
        connect(m_offlineRetryLists, &QPushButton::clicked, this, [this] { openOfflineShelf(); });
        btnRow->addWidget(m_offlineRetryLists);
        btnRow->addStretch(1);
        outer->addLayout(btnRow);

        // Cached songs, shown by refreshOfflineList() in offline mode only. While
        // hidden the section takes no room, so the page is the plain retry screen.
        // Its own top margin stands in for a spacing item, which would stay behind.
        m_offlineBox = new QWidget;
        m_offlineBox->setVisible(false);
        auto *offRow = new QHBoxLayout(m_offlineBox);
        offRow->setContentsMargins(0, 24, 0, 0);
        auto *offCol = new QWidget;
        offCol->setMaximumWidth(560);
        auto *ov = new QVBoxLayout(offCol);
        ov->setContentsMargins(0, 0, 0, 0);
        // Centre the constrained column within the page, like the body above.
        offRow->addStretch(1);
        offRow->addWidget(offCol, 6);
        offRow->addStretch(1);

        // Same heading as the cache list in Settings (and its catalog entry).
        const QString cachedTitle =
            QCoreApplication::translate("SettingsDialog", "Cached tracks");
        auto *offTitle = new QLabel(cachedTitle);
        QFont of = offTitle->font();
        of.setPointSize(of.pointSize() + 2);
        of.setBold(true);
        offTitle->setFont(of);
        ov->addWidget(offTitle);

        auto *offHint = new QLabel(tr("These songs are kept on this device and "
                                      "play without a connection."));
        offHint->setWordWrap(true);
        ov->addWidget(offHint);

        // Activate a row (double-click or Enter) to play it; the songs after it
        // follow, through the same queue path as every other track list.
        m_offlineList = new QListWidget;
        m_offlineList->setAccessibleName(cachedTitle);
        m_offlineList->setSelectionMode(QAbstractItemView::SingleSelection);
        m_offlineList->setAlternatingRowColors(true); // two-line rows: tell songs apart
        connect(m_offlineList, &QListWidget::itemActivated, this,
                [this](QListWidgetItem *it) {
                    playFrom(m_offlineTracks, m_offlineList->row(it));
                });
        ov->addWidget(m_offlineList, 1);

        // Pause/resume what is playing — the transport bar's own button look. With
        // nothing loaded it starts the selected song (the first when none is).
        m_offlinePlayBtn = iconButton(style()->standardIcon(QStyle::SP_MediaPlay), tr("Play"));
        connect(m_offlinePlayBtn, &QToolButton::clicked, this, [this] {
            const int st = DZState();
            if (st == 1 || st == 2 || st == 3) // Loading / Playing / Paused
                togglePause();
            else
                playFrom(m_offlineTracks, qMax(0, m_offlineList->currentRow()));
        });
        ov->addWidget(m_offlinePlayBtn, 0, Qt::AlignHCenter);

        outer->addWidget(m_offlineBox, 6);

        outer->addStretch(1);
        // Appended after the app (0); becomes index 1 at a cold offline launch,
        // or index 2 if the Free-account block page was created first. We select
        // it by pointer below, so the exact index never matters.
        m_rootStack->addWidget(m_noInternetPage);
    }

    m_offlineRetryLists->setVisible(!m_coldOwner.isEmpty());
    m_rootStack->setCurrentWidget(m_noInternetPage);
    statusBar()->showMessage(tr("No Internet Connection"));
    refreshOfflineList();
}

// Fill the cached-songs section of the No-Internet page. It is shown only while
// that page is up, the engine is in offline mode (DZOfflineMode) and the cache
// lists at least one track; otherwise the page stays the plain retry screen.
// Playback goes through playFrom(), so the queue, the hidden transport bar and
// the media keys behave as usual and are already right when a Retry succeeds —
// which is why the poll timer runs here without a login (see tick()). Nothing
// else is offered offline: no history, no resume, no downloads.
void MainWindow::refreshOfflineList() {
    if (!m_offlineBox || m_loggedIn ||
        m_rootStack->currentWidget() != m_noInternetPage)
        return;
    const int keepRow = m_offlineList->currentRow(); // a failed Retry rebuilds the list
    m_offlineTracks.clear();
    m_offlineList->clear();
    m_offlineMarkedId.clear();
    if (DZOfflineMode()) {
        const QJsonObject obj =
            QJsonDocument::fromJson(takeJson(DZCacheJSON())).object();
        for (const QJsonValue &v : obj.value("tracks").toArray()) {
            const QJsonObject o = v.toObject();
            Track t;
            t.id = o.value("id").toString();
            if (t.id.isEmpty())
                continue;
            // Songs cached before 4.0 carry no title: same fallback as Settings.
            t.name = o.value("title").toString();
            if (t.name.isEmpty())
                t.name = QCoreApplication::translate("SettingsDialog", "Track %1").arg(t.id);
            t.artistLine = o.value("artist").toString();
            t.durationMs = static_cast<qint64>(o.value("durationMs").toDouble());
            m_offlineTracks.push_back(t);
            // Title over artist on two lines, so no reading order is baked in.
            auto *it = new QListWidgetItem(
                t.artistLine.isEmpty() ? t.name : t.name + QStringLiteral("\n") + t.artistLine);
            it->setData(Qt::UserRole, t.id);
            m_offlineList->addItem(it);
        }
    }

    m_offlineActive = !m_offlineTracks.isEmpty();
    m_offlineBox->setVisible(m_offlineActive);
    if (!m_offlineActive)
        return;
    if (keepRow >= 0 && keepRow < m_offlineList->count())
        m_offlineList->setCurrentRow(keepRow);
    refreshOfflineControls(DZState());
    if (!m_poll->isActive()) {
        m_lastFinished = DZFinishedCount();
        m_poll->start();
    }
}

// Keep the No-Internet page's play/pause button and playing-row mark in step
// with the engine (called from tick() while the cached-songs section is live).
void MainWindow::refreshOfflineControls(int state) {
    if (!m_offlinePlayBtn || !m_offlineList)
        return;
    const QString playLabel = state == 2 ? tr("Pause") : tr("Play");
    if (m_offlinePlayBtn->accessibleName() != playLabel) { // as in tick()
        m_offlinePlayBtn->setIcon(style()->standardIcon(
            state == 2 ? QStyle::SP_MediaPause : QStyle::SP_MediaPlay));
        m_offlinePlayBtn->setAccessibleName(playLabel);
        m_offlinePlayBtn->setToolTip(playLabel);
    }
    const QString cur = m_hasCurrent ? m_current.id : QString();
    if (cur == m_offlineMarkedId)
        return;
    m_offlineMarkedId = cur;
    // Bold + accent on the playing row, like the Up-Next panel.
    for (int i = 0; i < m_offlineList->count(); ++i) {
        QListWidgetItem *it = m_offlineList->item(i);
        if (!cur.isEmpty() && it->data(Qt::UserRole).toString() == cur) {
            QFont f = it->font();
            f.setBold(true);
            it->setFont(f);
            it->setForeground(theme::accentText());
        } else {
            it->setData(Qt::FontRole, QVariant());
            it->setData(Qt::ForegroundRole, QVariant());
        }
    }
}

// ---- browse ---------------------------------------------------------------

// Seed the liked-ids mirror from the engine at login so the transport heart is
// truthful for EVERY track from the first play — not only after the Liked Songs
// view has been visited. DZFavoriteIDsJSON fetches favorites over the network,
// so it runs on a worker; the rebuild + heart repaint marshal back to the GUI
// thread. loadFavorites() later rebuilds this from the full favorites load.
void MainWindow::seedFavorites() {
    if (!m_loggedIn)
        return;
    const int lgen = m_listenerGen;
    const int version = m_likeVersion;
    QtConcurrent::run([this, lgen, version] {
        const QByteArray j = takeJson(DZFavoriteIDsJSON());
        QMetaObject::invokeMethod(this, [this, j, lgen, version] {
            if (outdated(lgen))
                return;
            if (version != m_likeVersion) { // a song was liked or unliked meanwhile
                seedFavorites();
                return;
            }
            const QJsonDocument ids = QJsonDocument::fromJson(j);
            if (!ids.isArray())
                return; // not read: the hearts stay
            m_likedIds.clear();
            for (const QJsonValue &v : ids.array())
                m_likedIds.insert(v.toString());
            refreshLikeButton();
        }, Qt::QueuedConnection);
    });
}

// On the page while it has nothing to show; else what is there stays.
void MainWindow::showFailed(QLabel *label, bool nothingThere) {
    label->setVisible(nothingThere);
    if (nothingThere)
        statusBar()->clearMessage();
    else
        statusBar()->showMessage(tr("Couldn't load results"), 5000);
}

void MainWindow::loadFavorites() {
    if (!m_loggedIn)
        return;
    const int want = ++m_listGen;
    statusBar()->showMessage(tr("Loading…"));
    const int version = m_likeVersion;
    const int listener = m_listenerGen;
    QtConcurrent::run([this, want, version, listener] {
        const QByteArray j = takeJson(DZFavoritesJSON());
        QMetaObject::invokeMethod(this, [this, j, want, version, listener] {
            if (outdated(listener))
                return; // the hearts are not theirs either
            if (version != m_likeVersion) { // a song was liked or unliked meanwhile
                if (want == m_listGen)
                    loadFavorites();
                return;
            }
            if (jsonFailed(j)) {
                if (want == m_listGen)
                    showFailed(m_tracksFailed, m_tableTracks.isEmpty());
                return;
            }
            const QVector<Track> tracks = parseTracks(j);
            // This IS the full liked set — clear + rebuild the mirror so unlikes
            // made elsewhere (phone, web, another device) are pruned, not just
            // additions accumulated.
            m_likedIds.clear();
            for (const Track &t : tracks)
                m_likedIds.insert(t.id);
            refreshLikeButton();
            if (want != m_listGen)
                return; // the table shows something else by now
            m_tracksFailed->hide();
            m_tableTracks = tracks;
            fillTrackTable(m_trackTable, tracks);
            statusBar()->showMessage(tr("Liked Songs — %n track(s)", "", int(tracks.size())), 3000);
        }, Qt::QueuedConnection);
    });
}

QVector<Track> MainWindow::flowRows(const QByteArray &json) {
    return parseQueue(json);
}

void MainWindow::loadFlow() {
    if (!m_loggedIn || m_profileSwitching)
        return;
    ++m_mixGen;
    ++m_listGen;
    m_stack->setCurrentWidget(m_flowPage);
    m_flowPage->openPage();
}

// ---- start radio (song/artist mix) ----------------------------------------

// Every radio answers in the same {tracks:[...]} shape as Flow.
void MainWindow::startTrackRadio(const QString &trackId) {
    if (m_loggedIn && !trackId.isEmpty())
        startMix([id = trackId.toUtf8()] { return takeJson(DZTrackMixJSON(cstr(id))); }, tr("Radio"));
}

void MainWindow::startArtistRadio(const QString &artistId) {
    if (m_loggedIn && !artistId.isEmpty())
        startMix([id = artistId.toUtf8()] { return takeJson(DZArtistMixJSON(cstr(id))); }, tr("Radio"));
}

void MainWindow::startStation(const QString &id, const QString &name) {
    startMix([id = id.toUtf8()] { return takeJson(DZStationTracksJSON(cstr(id))); }, name);
}

// The radio asked for last is the one that plays. Who went elsewhere before its songs
// were here stays there.
void MainWindow::startMix(std::function<QByteArray()> fetch, const QString &title) {
    statusBar()->showMessage(tr("Starting radio…"));
    const int mix = ++m_mixGen;
    const int list = m_listGen;
    QtConcurrent::run([this, fetch, title, mix, list] {
        const QByteArray j = fetch();
        QMetaObject::invokeMethod(this, [this, j, title, mix, list] {
            if (mix != m_mixGen)
                return;
            if (jsonFailed(j)) {
                statusBar()->showMessage(tr("Couldn't load results"), 5000);
                return;
            }
            const QVector<Track> tracks = parseTracks(j);
            if (list == m_listGen || tracks.isEmpty())
                playMix(tracks, title);
            else
                playFrom(tracks, 0);
        }, Qt::QueuedConnection);
    });
}

// Shared radio landing: show the mix in the shared track table (stack 1) and
// auto-play from the top.
void MainWindow::playMix(const QVector<Track> &tracks, const QString &title) {
    if (tracks.isEmpty()) {
        statusBar()->showMessage(tr("No radio available for this"), 3000);
        return;
    }
    leavePage();
    showList({1, title, tracks});
    playFrom(tracks, 0);
    statusBar()->showMessage(tr("Radio — %n track(s)", "", int(tracks.size())), 3000);
}

// Charts, of all music or of m_genreId: tracks fill the charts track table; albums, artists and
// playlists fill the grid below (each tile opens its existing detail view).
void MainWindow::loadCharts() {
    if (!m_loggedIn)
        return;
    statusBar()->showMessage(tr("Loading…"));
    QtConcurrent::run([this, genre = m_genreId, listener = m_listenerGen] {
        const QByteArray j = takeJson(genre.isEmpty() ? DZChartsJSON() : DZGenreChartsJSON(cstr(genre.toUtf8())));
        QMetaObject::invokeMethod(this, [this, j, genre, listener] {
            if (genre != m_genreId || listener != m_listenerGen)
                return; // another genre was opened meanwhile
            if (jsonFailed(j)) {
                showFailed(m_chartsFailed, m_chartsTracks.isEmpty() && !m_chartsResults->count());
                return;
            }
            m_chartsFailed->hide();
            const QJsonObject obj = QJsonDocument::fromJson(j).object();

            m_chartsTracks.clear();
            for (const QJsonValue &v : obj.value("tracks").toArray())
                m_chartsTracks.push_back(parseTrack(v.toObject()));
            fillTrackTable(m_chartsTrackTable, m_chartsTracks);

            m_chartsAlbums.clear();
            m_chartsArtists.clear();
            m_chartsPlaylists.clear();
            for (const QJsonValue &v : obj.value("albums").toArray())
                m_chartsAlbums.push_back(parseAlbum(v.toObject()));
            for (const QJsonValue &v : obj.value("artists").toArray())
                m_chartsArtists.push_back(parseArtistInfo(v.toObject()));
            for (const QJsonValue &v : obj.value("playlists").toArray())
                m_chartsPlaylists.push_back(parsePlaylist(v.toObject()));

            // kind tags in UserRole: 0 album, 1 playlist, 2 artist.
            m_chartsResults->clear();
            auto addTile = [this](const QString &text, const QString &art,
                                       int kind, int idx) {
                auto *it = addCard(m_chartsResults, text, art);
                it->setData(Qt::UserRole, kind);
                it->setData(Qt::UserRole + 1, idx);
                return it;
            };
            for (int i = 0; i < m_chartsAlbums.size(); ++i)
                tagCard(addTile(m_chartsAlbums[i].name + "\n" + m_chartsAlbums[i].artistLine,
                        m_chartsAlbums[i].artworkUrl, 0, i),
                        QStringLiteral("album"), m_chartsAlbums[i].id, m_chartsAlbums[i].name);
            for (int i = 0; i < m_chartsArtists.size(); ++i)
                tagCard(addTile(m_chartsArtists[i].name + "\n" + tr("Artist"),
                        m_chartsArtists[i].artworkUrl, 2, i),
                        QStringLiteral("artist"), m_chartsArtists[i].id, m_chartsArtists[i].name);
            for (int i = 0; i < m_chartsPlaylists.size(); ++i)
                tagCard(addTile(m_chartsPlaylists[i].name + "\n" + m_chartsPlaylists[i].owner,
                        m_chartsPlaylists[i].artworkUrl, 1, i),
                        QStringLiteral("playlist"), m_chartsPlaylists[i].id, m_chartsPlaylists[i].name,
                        m_chartsPlaylists[i].ownerId);

            statusBar()->showMessage(
                genre.isEmpty() ? tr("Charts — %n track(s)", "", int(m_chartsTracks.size()))
                                : tr("%n track(s)", "", int(m_chartsTracks.size())), 3000);
        }, Qt::QueuedConnection);
    });
}

bool MainWindow::owns(const Playlist &p) const {
    return m_libraryUser.toULongLong() > 0 && p.ownerId == m_libraryUser;
}

void MainWindow::loadPlaylists() {
    if (!m_loggedIn || m_profileSwitching || m_libraryBusy) return;
    m_reloadLibrary = false;
    m_libraryBusy = true;
    const auto request = ++m_libraryRequest;
    const auto key = m_listenerKey;
    m_library = {};
    renderLibrary();
    QtConcurrent::run([this, request, key] {
        auto data = QJsonDocument::fromJson(takeJson(DZLibraryJSON())).object();
        if (key.isEmpty() || data.value("listener").toString().toUtf8() != key ||
            takeJson(DZListenerKey()) != key)
            data = {};
        // A corrupt row can hide an existing favorite. Only the affected shelf
        // becomes unknown, so the other two can still be used.
        for (const auto &field : {"albums", "artists", "playlists"}) {
            const auto rows = data.value(field).toArray();
            for (const auto &row : rows) {
                if (!row.toObject().value("id").toString().toULongLong()) {
                    data.remove(field);
                    break;
                }
            }
        }
        QMetaObject::invokeMethod(this, [this, request, data] {
            if (request != m_libraryRequest) return;
            m_libraryBusy = false;
            if (m_reloadLibrary) {
                m_reloadLibrary = false;
                loadPlaylists();
                return;
            }
            m_library = data;
            renderLibrary();
        }, Qt::QueuedConnection);
    });
}

void MainWindow::renderLibrary() {
    m_playlistGrid->clear();
    m_savedAlbums.clear();
    m_playlists.clear();
    m_followedArtists.clear();
    const int tab = m_shelves->currentIndex();
    const auto rows = m_library.value(tab == 0 ? "albums" : tab == 1 ? "playlists" : "artists");
    m_retryShelf->setVisible(!m_libraryBusy && !rows.isArray());
    m_shelfStatus->setText(m_libraryBusy ? tr("Loading…") :
                           !rows.isArray() ? tr("Library unavailable") :
                           rows.toArray().isEmpty() ? tr("No items yet") : QString());
    m_shelfStatus->setVisible(!m_shelfStatus->text().isEmpty());
    for (const auto &value : rows.toArray()) {
        const auto obj = value.toObject();
        if (tab == 0) {
            const auto a = parseAlbum(obj);
            auto *it = addCard(m_playlistGrid, a.name + "\n" + a.artistLine, a.artworkUrl);
            it->setData(Qt::UserRole, int(m_savedAlbums.size()));
            tagCard(it, QStringLiteral("album"), a.id, a.name);
            m_savedAlbums.append(a);
        } else if (tab == 1) {
            const auto p = parsePlaylist(obj);
            QString sub = tr("%n track(s)", "", p.trackCount);
            if (p.collaborative) sub += QStringLiteral(" · ") + tr("Collaborative");
            auto *it = addCard(m_playlistGrid, p.name + "\n" + sub, p.artworkUrl);
            it->setData(Qt::UserRole, int(m_playlists.size()));
            tagCard(it, QStringLiteral("playlist"), p.id, p.name, p.ownerId);
            m_playlists.append(p);
        } else {
            const auto a = parseArtistInfo(obj);
            auto *it = addCard(m_playlistGrid, a.name, a.artworkUrl);
            it->setData(Qt::UserRole, int(m_followedArtists.size()));
            tagCard(it, QStringLiteral("artist"), a.id, a.name);
            m_followedArtists.append(a);
        }
    }
    refreshLibraryActions();
}

void MainWindow::refreshLibraryActions() {
    for (const auto &update : m_libraryUpdates) update();
}

void MainWindow::installLibraryAction(QListWidget *grid, QHBoxLayout *header) {
    auto *button = new QPushButton;
    header->addWidget(button);
    button->hide();
    auto update = [this, grid, button] {
        button->hide();
        const auto *it = grid->currentItem();
        const QStringList card = it ? it->data(kCard).toStringList() : QStringList();
        if (card.isEmpty() || m_libraryBusy || grid->isHidden()) return; // the tab of another list is open
        const int kind = int(QStringList{"album", "playlist", "artist"}.indexOf(card[0]));
        const QString id = card[1];
        if (kind < 0 || id.isEmpty() || (kind == 1 && card[3] == m_libraryUser)) return;
        const QByteArray type = card[0].toLatin1();
        const auto rows = m_library.value(QString::fromLatin1(type) + "s");
        bool saved = false;
        for (const auto &row : rows.toArray()) {
            const auto obj = row.toObject();
            if (obj.value("id").toString() != id) continue;
            if (kind == 1 && (obj.value("ownerId").toString().toULongLong() == 0 ||
                              m_libraryUser.toULongLong() == 0 || owns(parsePlaylist(obj)))) return;
            saved = true;
            break;
        }
        button->setText(!rows.isArray() ? tr("Retry") :
                        kind == 0 ? (saved ? tr("Remove album") : tr("Save album")) :
                        kind == 1 ? (saved ? tr("Unfollow playlist") : tr("Follow playlist")) :
                                    (saved ? tr("Unfollow artist") : tr("Follow artist")));
        button->setProperty("kind", type);
        button->setProperty("itemId", id);
        button->setProperty("save", !saved);
        button->show();
    };
    m_libraryUpdates.append(update);
    connect(grid, &QListWidget::currentItemChanged, this, [this, update, grid] {
        update();
        if (grid->currentItem() && !m_listenerKey.isEmpty() && m_library.isEmpty())
            loadPlaylists();
    });
    connect(button, &QPushButton::clicked, this, [this, button] {
        if (m_libraryBusy || m_profileSwitching || !m_loggedIn || button->isHidden()) return;
        const auto type = button->property("kind").toByteArray();
        const auto id = button->property("itemId").toByteArray();
        const bool save = button->property("save").toBool();
        if (!m_library.value(QString::fromLatin1(type) + "s").isArray()) {
            loadPlaylists();
            return;
        }
        const auto key = m_listenerKey;
        const auto request = ++m_libraryRequest;
        m_libraryBusy = true;
        refreshLibraryActions();
        QtConcurrent::run([this, key, request, type, id, save] {
            const int ok = DZSetLibraryFavorite(cstr(key), cstr(type), cstr(id), save);
            QMetaObject::invokeMethod(this, [this, request, ok] {
                if (request != m_libraryRequest) return;
                m_libraryBusy = false;
                loadPlaylists();
                if (!ok) statusBar()->showMessage(tr("Check your library to confirm the change"), 5000);
            }, Qt::QueuedConnection);
        });
    });
}

// "name · owner", plus "· Collaborative" when the playlist is one.
QString MainWindow::playlistHeader(const Playlist &p) {
    QString s = p.owner.isEmpty() ? p.name : p.name + "   ·   " + p.owner;
    if (p.collaborative)
        s += QStringLiteral("   ·   ") + tr("Collaborative");
    return s;
}

namespace {

bool matchingPlaylist(const QJsonObject &list, const QString &id) {
    // The bridge normally returns just tracks. An explicit ID must agree.
    return !list.contains("error") && (!list.contains("id") || list.value("id").toString() == id);
}

// Reject partial pages and non-song rows before presenting a full-list write.
// The count and permission must come from this read, not the shelf tile.
bool editableOrder(const QString &id, const QByteArray &browse, const QJsonObject &metadata) {
    const auto list = QJsonDocument::fromJson(browse).object();
    const auto data = metadata.value("playlist").toObject();
    const auto rows = list.value("tracks").toArray();
    if (metadata.contains("error") || !matchingPlaylist(list, id) || data.value("id").toString() != id ||
        !data.value("canEdit").toBool() || data.value("trackCount").toInt(-1) != rows.size() ||
        rows.size() < 2)
        return false;
    for (const auto &value : rows) {
        const auto row = value.toObject();
        const auto song = row.value("id").toString();
        const auto number = song.toULongLong();
        if (!number || QString::number(number) != song || row.contains("kind"))
            return false;
    }
    return true;
}

bool repeatedSongs(const QVector<Track> &tracks) {
    QSet<QString> seen;
    for (const auto &t : tracks) {
        if (seen.contains(t.id)) return true;
        seen.insert(t.id);
    }
    return false;
}

// The move was accepted and the playlist, read twice since, has another order.
bool otherOrder(const QString &id, const QJsonObject &reply, const QByteArray &browse) {
    const auto list = QJsonDocument::fromJson(browse).object();
    const auto order = reply.value("order").toArray(), rows = list.value("tracks").toArray();
    if (reply.contains("error") || reply.value("status").toString() != "differs" || order.isEmpty() ||
        !matchingPlaylist(list, id) || rows.size() != order.size())
        return false;
    for (int i = 0; i < rows.size(); ++i) {
        const auto song = rows.at(i).toObject();
        if (song.value("id") != order.at(i) || song.contains("kind")) return false;
    }
    return true;
}

bool verifiedMove(const QString &id, const QJsonArray &expected,
                  const QJsonObject &reply, const QByteArray &browse) {
    const auto list = QJsonDocument::fromJson(browse).object();
    const auto rows = list.value("tracks").toArray();
    if (reply.contains("error") || reply.value("status").toString() != "ok" ||
        reply.value("id").toString() != id || reply.value("order").toArray() != expected ||
        !matchingPlaylist(list, id) || rows.size() != expected.size())
        return false;
    for (int i = 0; i < rows.size(); ++i) {
        const auto song = rows.at(i).toObject();
        if (song.value("id") != expected.at(i) || song.contains("kind")) return false;
    }
    return true;
}

} // namespace

void MainWindow::openPlaylist(const Playlist &p) {
    Place to{1, playlistHeader(p)};
    to.playlistId   = p.id;
    to.playlistName = p.name;
    to.canEdit      = p.canEdit;
    to.cover        = p.artworkUrl;
    openList(to);
}

void MainWindow::openAlbum(const Album &a) {
    Place to{1, a.artistLine.isEmpty() ? a.name : a.name + "   ·   " + a.artistLine};
    to.albumId   = a.id;
    to.albumName = a.name;
    to.cover     = a.artworkUrl;
    openList(to);
}

void MainWindow::openList(const Place &to) {
    statusBar()->showMessage(tr("Loading…"));
    const int want = ++m_listGen;
    const QByteArray owner = m_listenerKey;
    const auto epoch = m_orderEpoch;
    QtConcurrent::run([this, to, want, owner, epoch, listener = m_listenerGen] {
        Place p = to;
        const bool album = !p.albumId.isEmpty();
        const QByteArray id = (album ? p.albumId : p.playlistId).toUtf8();
        const QByteArray j = takeJson(album ? DZAlbumTracksJSON(cstr(id))
                                            : DZPlaylistTracksJSON(cstr(id)));
        p.failed = jsonFailed(j);
        p.tracks = parseTracks(j);
        if (album && p.albumName.isEmpty() && !p.tracks.isEmpty())
            p.header = p.albumName = p.tracks.first().albumName; // a link has no name
        const QJsonObject metadata = album ? QJsonObject()
            : QJsonDocument::fromJson(takeJson(DZPlaylistInfoJSON(cstr(id)))).object();
        const QJsonObject fresh = metadata.value("playlist").toObject();
        if (!fresh.isEmpty()) { // lookup failed: keep what the tile knew
            Playlist info = parsePlaylist(fresh);
            if (info.name.isEmpty())
                info.name = p.playlistName;
            p.playlistName = info.name;
            p.header       = playlistHeader(info);
            p.canEdit      = info.canEdit; // enables "Remove from this playlist" in the track menu
            if (p.cover.isEmpty())
                p.cover = info.artworkUrl;
        }
        if (p.cover.isEmpty() && !p.tracks.isEmpty())
            p.cover = p.tracks.first().artworkUrl;
        p.canMove = !album && !owner.isEmpty() && editableOrder(p.playlistId, j, metadata) &&
                    takeJson(DZListenerKey()) == owner;
        QMetaObject::invokeMethod(this, [this, p, want, epoch, listener] {
            if (want != m_listGen || m_profileSwitching || outdated(listener))
                return; // another page was opened meanwhile
            const bool refresh = m_stack->currentIndex() == 1 && m_currentAlbumId == p.albumId &&
                                 m_currentPlaylistId == p.playlistId;
            if (refresh && epoch != m_orderEpoch) {
                openList(here()); // a song was moved or removed since these were read
                return;
            }
            if (refresh && p.failed && !m_tableTracks.isEmpty()) {
                statusBar()->showMessage(tr("Couldn't load this list"), 5000);
                return; // what is there stays
            }
            if (!refresh)
                leavePage();
            showList(p);
            if (p.failed)
                statusBar()->clearMessage();
            else
                statusBar()->showMessage(tr("%n track(s)", "", int(p.tracks.size())), 3000);
        }, Qt::QueuedConnection);
    });
}

QString MainWindow::sharePage(const QString &kind, const QString &id) {
    const QString k = kind.trimmed();
    const QString i = id.trimmed();
    if (k.isEmpty() || i.isEmpty())
        return {};
    const QByteArray kb = k.toUtf8();
    const QByteArray ib = i.toUtf8();
    return QString::fromUtf8(takeJson(DZShareURL(cstr(kb), cstr(ib)))).trimmed();
}

void MainWindow::copyPage(const QString &kind, const QString &id) {
    const QString url = sharePage(kind, id);
    if (url.isEmpty())
        return;
    if (QClipboard *cb = QApplication::clipboard())
        cb->setText(url);
    statusBar()->showMessage(tr("Link copied"), 3000);
}

QAction *MainWindow::addCopyAction(QMenu *menu, const QString &kind, const QString &id) {
    if (!menu || sharePage(kind, id).isEmpty())
        return nullptr;
    return menu->addAction(tr("Copy link"));
}

// What the entries of a card's menu are about: kind, id, name and, of a playlist, its owner.
void MainWindow::tagCard(QListWidgetItem *it, const QString &kind, const QString &id,
                         const QString &name, const QString &ownerId) {
    it->setData(kCard, QStringList{kind, id, name, ownerId});
}

void MainWindow::installCardMenu(QListWidget *list) {
    list->setContextMenuPolicy(Qt::CustomContextMenu);
    connect(list, &QWidget::customContextMenuRequested, this,
            [this, list](const QPoint &pos) { showCardMenu(list, pos); });
}

void MainWindow::showCardMenu(QListWidget *list, const QPoint &pos) {
    const QListWidgetItem *it = list->itemAt(pos);
    const QStringList card = it ? it->data(kCard).toStringList() : QStringList();
    if (card.isEmpty())
        return;
    const int listener = m_listenerGen;
    QMenu menu(this);
    QAction *add = card[0] == QLatin1String("album") ? menu.addAction(tr("Add album to playlist…")) : nullptr;
    QAction *copy = addCopyAction(&menu, card[0], card[1]);
    if (menu.isEmpty())
        return;
    QAction *chosen = menu.exec(list->viewport()->mapToGlobal(pos));
    if (!chosen || listener != m_listenerGen || m_profileSwitching)
        return;
    if (chosen == add)
        pickPlaylist(card[2], {{"album", card[1]}});
    else if (chosen == copy)
        copyPage(card[0], card[1]);
}

bool MainWindow::openResolvedLink(const QString &kind, const QString &id) {
    if (id.isEmpty())
        return false;
    if (kind == QLatin1String("track")) {
        // The link has no more than the id. Without the rest the song plays all the same,
        // and the page already showing stays.
        ask(DZTrackDetailsJSON, id, this, [this, id, mix = ++m_mixGen](const QJsonObject &o) {
            if (mix != m_mixGen)
                return; // something else was started meanwhile
            Track t = parseTrack(o);
            t.id = id;
            playFrom({t}, 0);
        });
        return true;
    }
    if (kind == QLatin1String("episode")) {
        playLinkedEpisode(id);
        return true;
    }
    if (kind == QLatin1String("album")) {
        Album a;
        a.id = id;
        openAlbum(a); // openList finds the name
        return true;
    }
    if (kind == QLatin1String("playlist")) {
        Playlist p;
        p.id = id;
        openPlaylist(p);
        return true;
    }
    if (kind == QLatin1String("artist")) {
        openArtist(id); // the profile this page already loads
        return true;
    }
    if (kind == QLatin1String("show") || kind == QLatin1String("podcast")) {
        Podcast p;
        p.id = id;
        openPodcast(p);
        return true;
    }
    return false;
}

// Puts a list in the shared track table and brings that page to the front.
void MainWindow::showList(const Place &p) {
    m_tracksHeader->setText(p.header);
    m_currentPlaylistId   = p.playlistId;
    m_currentPlaylistName = p.playlistName;
    m_currentPlaylistCanEdit = p.canEdit;
    m_currentAlbumId      = p.albumId;
    m_currentAlbumName    = p.albumName;
    m_listCover           = p.cover;
    m_albumLine->showAlbum(p.albumId);
    updateListDownloadButton(p.liked);
    m_tracksFailed->setVisible(p.failed);
    m_tableTracks = p.tracks;
    fillTrackTable(m_trackTable, p.tracks);
    m_canMove = p.canMove;
    QWidget *focus = focusWidget();
    const bool moveFocus = focus && m_stack->isAncestorOf(focus);
    m_stack->setCurrentIndex(1);
    m_trackTable->setCurrentCell(p.row, 0);
    m_trackTable->scrollToTop();
    if (p.row >= 0)
        m_trackTable->scrollToItem(m_trackTable->item(p.row, 0), QAbstractItemView::PositionAtCenter);
    if (moveFocus)
        m_trackTable->setFocus();
}

// ---- back -----------------------------------------------------------------

MainWindow::Place MainWindow::here() const {
    Place p{m_stack->currentIndex()};
    if (p.page == 1)
        return {1, m_tracksHeader->text(), m_tableTracks, m_currentPlaylistId, m_currentPlaylistName,
                m_currentAlbumId, m_currentAlbumName, m_trackTable->currentRow(), {}, {},
                m_currentPlaylistCanEdit, !m_tracksFailed->isHidden(), m_canMove, m_savingLikes, m_listCover};
    if (p.page == 5)
        p.artistId = m_currentArtistId;
    if (p.page == 6) {
        p.header  = m_chartsTitle->text();
        p.genreId = m_genreId;
    }
    return p;
}

// A list that is still loading is not opened any more.
void MainWindow::dropList() {
    ++m_listGen;
    if (statusBar()->currentMessage() == tr("Loading…"))
        statusBar()->clearMessage();
}

void MainWindow::leavePage() {
    dropList();
    m_back.append(here());
    updateBack();
}

void MainWindow::goBack() {
    if (m_back.isEmpty())
        return;
    dropList();
    const Place p = m_back.takeLast();
    if (p.page == 1) {
        showList(p);
        if (p.tracks.isEmpty() && m_back.isEmpty())
            refreshPage(); // it was left before its songs arrived
    } else {
        if (p.page == 5 && p.artistId != m_currentArtistId)
            showArtist(p.artistId);
        if (p.page == 6 && p.genreId != m_genreId)
            showCharts(p.genreId, p.header);
        m_stack->setCurrentIndex(p.page);
        if (p.page == 7) {
            ++m_episodeRequest;
            m_episodeLoading = m_latestEpisodes = false;
            if (m_savedShows)
                requestPodcastShelf(); // a show may have been followed or unfollowed
        }
    }
    updateBack();
}

bool MainWindow::isOpen(int page) const {
    return m_stack->currentIndex() == page ||
           std::any_of(m_back.cbegin(), m_back.cend(), [page](const Place &p) { return p.page == page; });
}

void MainWindow::forgetPages() {
    dropList();
    m_back.clear();
    updateBack();
    leaveFlow();
}

// Flow's preview is let go once no way leads back to it.
void MainWindow::leaveFlow() {
    if (!isOpen(m_stack->indexOf(m_flowPage)))
        m_flowPage->dismiss();
}

void MainWindow::updateBack() {
    m_backAction->setEnabled(!m_back.isEmpty());
    m_tracksBack->setVisible(!m_back.isEmpty());
}

void MainWindow::refreshPage() {
    switch (m_stack->currentIndex()) {
    case 0: m_homePicksRead.invalidate(); loadHome(); break;
    case 1:
        if (!m_currentAlbumId.isEmpty() || !m_currentPlaylistId.isEmpty())
            openList(here());
        else if (m_back.isEmpty() && m_sidebar->currentRow() == 1)
            loadFavorites(); // not Flow or a radio: they would start over
        break;
    case 2: loadPlaylists(); break;
    case 3: runSearch(); break;
    case 5: showArtist(m_currentArtistId); break;
    case 6: loadCharts(); break;
    case 7: m_savedShows ? showSavedPodcasts() : runPodcastSearch(); break;
    case 8: m_latestEpisodes ? showLatestEpisodes() : loadEpisodes(); break;
    case 9: loadHistory(); break;
    case 10: loadExplore(); break;
    }
}

// The songs among the results (search.cpp).
void MainWindow::addFoundTracks(const QJsonArray &tracks, bool fresh) {
    if (fresh)
        m_searchTracks.clear();
    const int from = int(m_searchTracks.size());
    for (const QJsonValue &v : tracks)
        m_searchTracks.push_back(parseTrack(v.toObject()));
    fillTrackTable(m_searchTrackTable, m_searchTracks, from);
}

// ---- favourites (like / unlike) -------------------------------------------

// Paint the like button for the given liked state.
void MainWindow::setLikeButton(bool liked) {
    if (!m_likeBtn)
        return;
    m_likeBtn->setChecked(liked);
    m_likeBtn->setToolTip(liked ? tr("Remove from Liked Songs")
                                : tr("Add to Liked Songs"));
}

// Refresh the hearts from the local liked-state mirror: the current track's, and
// those in the track tables.
void MainWindow::refreshLikeButton() {
    setLikeButton(m_hasCurrent && !m_currentIsEpisode &&
                  m_likedIds.contains(m_current.id));
    refreshRowMarks();
}

// Transport heart: like/unlike whatever is playing. No is-liked query exists, so
// the intended state is shown immediately and reconciled from the result.
void MainWindow::toggleLikeCurrent() {
    refreshLikeButton(); // undo the button's own toggle until the state is known
    if (!m_hasCurrent || m_current.id.isEmpty()) {
        statusBar()->showMessage(tr("Nothing is playing"), 3000);
        return;
    }
    if (m_currentIsEpisode) {
        statusBar()->showMessage(tr("Podcast episodes can't be liked"), 3000);
        return;
    }
    const bool like = !m_likedIds.contains(m_current.id);
    setLikeButton(like); // optimistic; reconciled by likeTrack's result
    likeTrack(m_current.id, like);
}

// One-shot like/unlike on a worker; updates the local mirror + heart on success.
void MainWindow::likeTrack(const QString &trackId, bool like) {
    if (!m_loggedIn || trackId.isEmpty())
        return;
    if (m_profileSwitching || m_pendingLikes.contains(trackId)) return;
    m_pendingLikes.insert(trackId);
    const auto key = m_listenerKey;
    const int listener = m_listenerGen;
    const QByteArray idb = trackId.toUtf8();
    QtConcurrent::run([this, idb, trackId, like, listener, key] {
        const int okRes = DZSetLibraryFavorite(cstr(key), cstr("track"), cstr(idb), like);
        QMetaObject::invokeMethod(this, [this, okRes, trackId, like, listener] {
            if (listener != m_listenerGen) return;
            m_pendingLikes.remove(trackId);
            ++m_likeVersion;
            if (okRes) {
                if (like)
                    m_likedIds.insert(trackId);
                else
                    m_likedIds.remove(trackId);
                statusBar()->showMessage(like ? tr("Added to Liked Songs")
                                              : tr("Removed from Liked Songs"),
                                         3000);
            } else {
                statusBar()->showMessage(tr("Couldn't update Liked Songs"), 3000);
            }
            refreshLikeButton(); // paint the true state (also reverts a failed toggle)
        }, Qt::QueuedConnection);
    });
}

// ---- download -------------------------------------------------------------

void MainWindow::openDownloads(const QString &kind, const QString &id, const QString &name) {
    if (!m_loggedIn || m_profileSwitching || m_listenerKey.isEmpty()) return;
    if (!kind.isEmpty() && (!m_premium || id.isEmpty())) return;

    Downloads dialog(this, m_listenerKey, kind, id, name, m_quality, m_canHq, m_canHifi);
    connect(this, &MainWindow::listenerChanging, &dialog, &QDialog::reject);
    if (dialog.exec() == QDialog::Accepted && !kind.isEmpty())
        openDownloads({}, {}, dialog.notice());
}

// Save the current / a chosen track for OFFLINE playback (premium-only). Unlike
// file downloads, this stores the track in the engine's offline cache. Runs on
// a worker like every blocking DZ* call.
// m_offlineIds is not consulted: a badge can outlive the body, and the engine
// answers "cached" when the body is still there.
void MainWindow::downloadForOffline(const Track &t) {
    if (!m_loggedIn || t.id.isEmpty())
        return;
    if (!m_premium) { // belt-and-braces: the menu entries are disabled on Free plans
        statusBar()->showMessage(tr("Downloads require a paid Deezer plan"), 4000);
        return;
    }
    statusBar()->showMessage(tr("Saving for offline…"));
    const QByteArray idb = t.id.toUtf8();
    const int listener = m_listenerGen;
    QtConcurrent::run([this, idb, listener, owner = m_listenerKey] {
        if (!stillFor(owner))
            return;
        // takeJson frees the malloc'd result. The fetch + decrypt + store runs
        // entirely engine-side.
        const QByteArray status = takeJson(DZDownloadForOffline(cstr(idb)));
        const QJsonObject o = QJsonDocument::fromJson(status).object();
        const QString st = o.value("status").toString();
        const QString err = o.value("error").toString();
        QMetaObject::invokeMethod(this, [this, st, err, listener] {
            if (listener != m_listenerGen || m_profileSwitching) return;
            if (err.isEmpty()) {
                // A direct pin may finish after a listener change. Always use
                // the scoped snapshot, never add its ID optimistically.
                reloadOfflineIds();
                refreshOfflineIndicators();
                statusBar()->showMessage(st == QLatin1String("cached")
                                             ? tr("Already available offline")
                                             : tr("Available offline"),
                                         5000);
            } else {
                statusBar()->showMessage(tr("Offline download failed"), 5000);
                QMessageBox::warning(this, tr("Download for offline"), err);
            }
        }, Qt::QueuedConnection);
    });
}

// Seed m_offlineIds from DZCacheJSON so "Available offline" markers survive
// restarts and reflect removals, clears and evictions. A commit that lands
// during the read, or a listener who is not on screen yet, leaves the previous
// set in place; tick() tries again.
bool MainWindow::reloadOfflineIds() {
    const qint64 version = static_cast<qint64>(DZCacheVersion());
    QSet<QString> ids;
    const QJsonObject obj = QJsonDocument::fromJson(takeJson(DZCacheJSON())).object();
    for (const QJsonValue &v : obj.value("tracks").toArray()) {
        const QString id = v.toObject().value("id").toString();
        if (!id.isEmpty())
            ids.insert(id);
    }
    if (static_cast<qint64>(DZCacheVersion()) != version || !stillFor(m_listenerKey)) {
        m_cacheVersion = -1;
        return false;
    }
    m_cacheVersion = version;
    m_offlineIds = ids;
    refreshOfflineIndicators();
    return true;
}

// Repaint the "downloaded" markers after m_offlineIds changes: the now-playing
// badge, the track tables and the Up-Next panel.
void MainWindow::refreshOfflineIndicators() {
    if (m_offlineBadge)
        m_offlineBadge->setVisible(m_hasCurrent && !m_currentIsEpisode &&
                                   m_offlineIds.contains(m_current.id));
    refreshRowMarks();
    refreshQueuePanel();
}

// Header "Download album/playlist" button: dispatch to whichever unit the shared
// track table is currently showing (album takes precedence, then playlist).
void MainWindow::downloadCurrentList() {
    if (!m_currentAlbumId.isEmpty())
        openDownloads("album", m_currentAlbumId, m_currentAlbumName);
    else if (!m_currentPlaylistId.isEmpty())
        openDownloads("playlist", m_currentPlaylistId, m_currentPlaylistName);
}

void MainWindow::openOfflineShelf(bool prepare) {
    if (m_profileSwitching) return;
    const auto owner = m_loggedIn ? m_listenerKey : m_coldOwner;
    if (owner.isEmpty()) return;
    QJsonObject src;
    if (prepare) {
        if (!m_loggedIn || !m_premium) return;
        if (m_savingLikes)
            src = {{"kind", "liked"}, {"title", tr("Liked Songs")}};
        else if (!m_currentAlbumId.isEmpty())
            src = {{"kind", "album"}, {"id", m_currentAlbumId}, {"title", m_currentAlbumName}};
        else if (!m_currentPlaylistId.isEmpty())
            src = {{"kind", "playlist"}, {"id", m_currentPlaylistId}, {"title", m_currentPlaylistName}};
        else return;
        if (!m_savingLikes) src.insert("cover", m_listCover);
    }
    closeOfflineShelf();
    (new OfflineShelf(*this, owner))->openShelf(src);
}

void MainWindow::closeOfflineShelf() {
    for (auto *dialog : findChildren<OfflineShelf *>()) dialog->reject();
}

// Show + label the header buttons for the current view. Hidden for non-unit
// views (Flow / Radio / search etc.; Liked Songs can only be saved offline);
// shown but greyed out with a hint on Free plans, mirroring the single-track
// menu entry.
void MainWindow::updateListDownloadButton(bool liked) {
    const bool album    = !m_currentAlbumId.isEmpty();
    m_addAlbumBtn->setVisible(album);
    const bool playlist = !m_currentPlaylistId.isEmpty();
    if (m_copyListBtn)
        m_copyListBtn->setVisible(album || playlist);
    m_savingLikes = liked;
    if (m_saveList) {
        m_saveList->setVisible(album || playlist || liked);
        m_saveList->setEnabled(m_premium);
        m_saveList->setToolTip(m_premium ? tr("Save offline…") : tr("Downloads require a paid Deezer plan"));
    }
    if (!m_downloadListBtn)
        return;
    if (!album && !playlist) {
        m_downloadListBtn->setVisible(false);
        return;
    }
    m_downloadListBtn->setText(album ? tr("Download album")
                                     : tr("Download playlist"));
    m_downloadListBtn->setVisible(true);
    m_downloadListBtn->setEnabled(m_premium);
    m_downloadListBtn->setToolTip(m_premium ? QString()
                                            : tr("Requires a paid Deezer plan"));
}

// ---- add to playlist ------------------------------------------------------

// Load the user's playlists (fresh) then show the picker on the GUI thread.
void MainWindow::addTrackToPlaylist(const Track &t) {
    if (!t.id.isEmpty() && !t.isEpisode)
        pickPlaylist(t.name, {{"tracks", QJsonArray{t.id}}});
}

void MainWindow::pickPlaylist(const QString &name, const QJsonObject &selection) {
    if (!m_loggedIn || m_profileSwitching || m_playlistForm) return;
    statusBar()->showMessage(tr("Loading…"));
    const int listener = m_listenerGen;
    QtConcurrent::run([this, name, selection, listener] {
        QVector<Playlist> ps;
        const QJsonObject obj =
            QJsonDocument::fromJson(takeJson(DZLibraryPlaylistsJSON())).object();
        for (const QJsonValue &v : obj.value("playlists").toArray())
            if (v.toObject().value("canEdit").toBool())
                ps.push_back(parsePlaylist(v.toObject()));
        QMetaObject::invokeMethod(this, [this, name, selection, ps, listener] {
            if (outdated(listener) || m_profileSwitching) return;
            statusBar()->clearMessage();
            if (!m_playlistForm) showAddToPlaylistPicker(name, selection, ps);
        }, Qt::QueuedConnection);
    });
}

void MainWindow::showAddToPlaylistPicker(const QString &name, const QJsonObject &selection,
                                         const QVector<Playlist> &ps) {
    const int listener = m_listenerGen;
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Add to Playlist"));
    auto *v = new QVBoxLayout(&dlg);
    auto *prompt = new QLabel;
    prompt->setTextFormat(Qt::PlainText);
    prompt->setWordWrap(true);
    prompt->setText(tr("Add \"%1\" to:").arg(name));
    v->addWidget(prompt);
    auto *list = new QListWidget;
    auto *newItem = new QListWidgetItem(theme::icon({"list-add"}), tr("New playlist…"));
    newItem->setData(Qt::UserRole, -1);
    list->addItem(newItem);
    for (int i = 0; i < ps.size(); ++i) {
        auto *it = new QListWidgetItem(ps[i].name);
        it->setData(Qt::UserRole, i);
        list->addItem(it);
    }
    list->setCurrentRow(0);
    v->addWidget(list, 1);
    auto *bb = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    v->addWidget(bb);
    connect(bb, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(bb, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    connect(list, &QListWidget::itemActivated, &dlg, &QDialog::accept);
    {
        QScopedValueRollback<QDialog *> picker(m_playlistForm, &dlg);
        if (dlg.exec() != QDialog::Accepted) return;
    }
    QListWidgetItem *sel = list->currentItem();
    if (!sel)
        return;
    if (listener != m_listenerGen || m_profileSwitching) return;
    const int idx = sel->data(Qt::UserRole).toInt();

    if (idx < 0) {
        showPlaylistForm({}, selection);
    } else if (idx < ps.size() && ps[idx].canEdit && !ps[idx].id.isEmpty()) {
        showPlaylistForm(ps[idx], selection);
    }
}

void MainWindow::removeFromCurrentPlaylist(const Track &t, int row) {
    if (m_currentPlaylistId.isEmpty() || !m_currentPlaylistCanEdit || t.id.isEmpty())
        return;
    retirePlaylistOrder();
    m_canMove = false; // until the list is read again
    const int listener = m_listenerGen;
    const QString plid = m_currentPlaylistId;
    const QByteArray pid = plid.toUtf8();
    const QByteArray tid = t.id.toUtf8();
    const QString tid2 = t.id;
    const auto key = m_listenerKey;
    QtConcurrent::run([this, listener, pid, tid, plid, tid2, row, key] {
        const int okRes = DZEditPlaylist(cstr(key), cstr("remove"), cstr(pid), cstr(tid));
        QMetaObject::invokeMethod(this, [this, listener, okRes, plid, tid2, row] {
            if (listener != m_listenerGen)
                return;
            if (!okRes) {
                statusBar()->showMessage(tr("Couldn't remove from playlist"), 3000);
                return;
            }
            statusBar()->showMessage(tr("Removed from playlist"), 3000);
            // Drop the row locally if the table still shows this playlist + track.
            if (m_currentPlaylistId == plid && row >= 0 && row < m_tableTracks.size() &&
                m_tableTracks[row].id == tid2) {
                m_tableTracks.removeAt(row);
                fillTrackTable(m_trackTable, m_tableTracks);
            }
        }, Qt::QueuedConnection);
    });
}

// ---- playlist management -----------------------

void MainWindow::editPlaylist(int listener, QByteArray action, QByteArray item, QByteArray value,
                              QString success, QString failure) {
    if (listener != m_listenerGen || m_profileSwitching || !m_loggedIn) return;
    const auto key = m_listenerKey;
    QtConcurrent::run([this, listener, key, action, item, value, success, failure] {
        const int ok = DZEditPlaylist(cstr(key), cstr(action), cstr(item), cstr(value));
        QMetaObject::invokeMethod(this, [this, listener, ok, success, failure] {
            if (listener != m_listenerGen) return;
            statusBar()->showMessage(ok ? success : failure, 3000);
            if (!m_libraryBusy) loadPlaylists();
            else m_reloadLibrary = true;
        }, Qt::QueuedConnection);
    });
}

namespace {
// Esc and the window close button must not release a pending write for replay.
class PlaylistSettingsDialog final : public QDialog {
public:
    using QDialog::QDialog;
    bool saving = false;
    void reject() override { if (!saving) QDialog::reject(); }
};

} // namespace

// Whatever is open about the order of the songs shown (a menu, the move dialog,
// a read on its way) lapses.
void MainWindow::retirePlaylistOrder() {
    ++m_orderEpoch;
    emit playlistViewExpired();
}

void MainWindow::previewPlaylistMove(int row) {
    const auto id = m_currentPlaylistId;
    const auto owner = m_listenerKey;
    const auto epoch = m_orderEpoch;
    auto current = [&] {
        return m_loggedIn && !m_profileSwitching && m_stack->currentIndex() == 1 &&
               epoch == m_orderEpoch && id == m_currentPlaylistId && owner == m_listenerKey;
    };
    const auto songs = m_tableTracks;
    const int count = int(songs.size());
    if (!current() || m_playlistForm || !m_canMove || !m_currentPlaylistCanEdit ||
        owner.isEmpty() || id.isEmpty() || row < 0 || row >= count || count < 2 ||
        repeatedSongs(songs)) return;

    PlaylistSettingsDialog dialog(this);
    QScopedValueRollback<QDialog *> active(m_playlistForm, &dialog);
    dialog.setWindowTitle(tr("Move song…"));
    auto *layout = new QVBoxLayout(&dialog);
    auto *title = new QLabel;
    title->setTextFormat(Qt::PlainText);
    title->setText(songs[row].name + QStringLiteral(" · ") + songs[row].artistLine);
    title->setWordWrap(true);
    layout->addWidget(title);
    auto *form = new QFormLayout;
    auto *position = new QSpinBox;
    position->setRange(1, count);
    position->setValue(row + 1);
    form->addRow(tr("New &position:"), position);
    layout->addLayout(form);
    auto *preview = new QListWidget;
    preview->setAccessibleName(tr("Playlist preview"));
    preview->setFocusPolicy(Qt::StrongFocus);
    preview->setSelectionMode(QAbstractItemView::NoSelection);
    preview->setTextElideMode(Qt::ElideRight);
    layout->addWidget(preview, 1);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel);
    auto *save = buttons->button(QDialogButtonBox::Save);
    save->setText(tr("Save"));
    save->setDefault(true);
    buttons->button(QDialogButtonBox::Cancel)->setText(tr("Cancel"));
    layout->addWidget(buttons);
    const auto render = [=](int value) {
        auto rows = songs;
        rows.move(row, value - 1);
        preview->clear();
        for (int i = 0; i < count; ++i) {
            const QString text = QString::number(i + 1) + QStringLiteral(".  ") +
                rows[i].name + QStringLiteral("   ·   ") + rows[i].artistLine;
            auto *item = new QListWidgetItem(text, preview);
            item->setToolTip(Qt::convertFromPlainText(text));
            item->setData(Qt::UserRole, rows[i].id);
        }
        auto *moved = preview->item(value - 1);
        auto font = moved->font();
        font.setBold(true);
        moved->setFont(font);
        preview->scrollToItem(moved, QAbstractItemView::PositionAtCenter);
        save->setEnabled(value != row + 1);
    };
    connect(position, &QSpinBox::valueChanged, &dialog, render);
    render(row + 1);
    position->selectAll();
    position->setFocus();
    const int height = qMin(count, 9) * (preview->sizeHintForRow(0) + 2) + 2 * preview->frameWidth();
    preview->setMinimumHeight(height);
    dialog.resize(470, dialog.sizeHint().height());
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    connect(this, &MainWindow::playlistViewExpired, &dialog, [&] { dialog.done(QDialog::Rejected); });

    // A queued task may outlive this dialog. Retire its one approval on the
    // GUI thread. The worker claims it only after the native listener lookup.
    auto approval = std::make_shared<std::atomic_bool>(true);
    connect(&dialog, &QDialog::finished, &dialog, [approval] { *approval = false; });
    struct Answer { QJsonObject reply; QByteArray rows; };
    QFutureWatcher<Answer> watcher;
    QJsonArray expected;
    int target = row;
    connect(buttons, &QDialogButtonBox::accepted, &dialog, [&] {
        position->interpretText();
        const int to = position->value() - 1;
        if (dialog.saving || !current() || !m_currentPlaylistCanEdit || !m_canMove ||
            to == row || to < 0 || to >= count || songs.size() != m_tableTracks.size()) return;
        QJsonArray ids;
        for (int i = 0; i < count; ++i) {
            if (songs[i].id != m_tableTracks[i].id || m_tableTracks[i].isEpisode) return;
            ids.append(songs[i].id);
        }
        target = to;
        expected = ids;
        expected.insert(to, expected.takeAt(row));
        const auto body = QJsonDocument(QJsonObject{
            {"action", "move"}, {"id", id}, {"tracks", ids}, {"from", row}, {"to", to}
        }).toJson(QJsonDocument::Compact);
        dialog.saving = true;
        m_canMove = false; // until Deezer confirms the new order
        position->setEnabled(false);
        buttons->setEnabled(false);
        save->setText(tr("Saving…"));
        watcher.setFuture(QtConcurrent::run([owner, approval, body, pid = id.toUtf8()] {
            Answer answer;
            if (takeJson(DZListenerKey()) != owner || !approval->exchange(false)) return answer;
            const auto response = takeJson(DZPlaylistFormJSON(cstr(owner), cstr(body)));
            answer.reply = QJsonDocument::fromJson(response).object();
            // The editor already reread the IDs. Browse for display metadata
            // even on a lost reply. A matching browse alone cannot confirm it.
            if (answer.reply.value("status").toString() != "listener" && takeJson(DZListenerKey()) == owner)
                answer.rows = takeJson(DZPlaylistTracksJSON(cstr(pid)));
            if (takeJson(DZListenerKey()) != owner) return Answer{};
            return answer;
        }));
    });
    connect(&watcher, &QFutureWatcher<Answer>::finished, &dialog, [&] { dialog.accept(); });
    const auto result = dialog.exec();
    *approval = false;
    if (result != QDialog::Accepted || !dialog.saving || !watcher.isFinished() || !current()) return;
    const auto answer = watcher.result();
    if (otherOrder(id, answer.reply, answer.rows)) {
        // Deezer said yes and has another order. It is the one to go on from.
        m_tableTracks = parseTracks(answer.rows);
        fillTrackTable(m_trackTable, m_tableTracks);
        m_canMove = true;
        statusBar()->showMessage(tr("The order on Deezer may differ from the one you chose. This is the order there now."));
        return;
    }
    if (!verifiedMove(id, expected, answer.reply, answer.rows)) {
        // Keep the displayed snapshot and require a new read. Never retry a write.
        retirePlaylistOrder();
        m_currentPlaylistCanEdit = false;
        m_tracksFailed->show(); // its Retry reads the list again
        statusBar()->showMessage(tr("Move unconfirmed. Reload the playlist before editing again."));
        return;
    }
    m_tableTracks = parseTracks(answer.rows);
    fillTrackTable(m_trackTable, m_tableTracks);
    m_canMove = true;
    m_trackTable->setCurrentCell(target, 0);
    m_trackTable->scrollToItem(m_trackTable->item(target, 0), QAbstractItemView::PositionAtCenter);
    statusBar()->showMessage(tr("Song moved"), 3000);
}

void MainWindow::showPlaylistForm(const Playlist &playlist, const QJsonObject &selection) {
    const bool creating = playlist.id.isEmpty();
    const bool appending = !creating && !selection.isEmpty();
    if (!m_loggedIn || m_profileSwitching || m_listenerKey.isEmpty() || m_playlistForm ||
        (!creating && !(appending ? playlist.canEdit : owns(playlist)))) return;
    const auto key = m_listenerKey;
    const int listener = m_listenerGen;
    PlaylistSettingsDialog dlg(this);
    QScopedValueRollback<QDialog *> active(m_playlistForm, &dlg);
    dlg.setWindowTitle(appending ? tr("Add to Playlist") : creating ? tr("New Playlist") : tr("Edit Playlist"));
    auto *layout = new QVBoxLayout(&dlg);
    auto *status = new QLabel;
    status->setTextFormat(Qt::PlainText);
    status->setWordWrap(true);
    status->hide();
    layout->addWidget(status);

    auto *fields = new QWidget;
    auto *form = new QFormLayout(fields);
    form->setContentsMargins(0, 0, 0, 0);
    form->setFieldGrowthPolicy(QFormLayout::AllNonFixedFieldsGrow);
    form->setRowWrapPolicy(QFormLayout::WrapLongRows);
    auto *title = new QLineEdit;
    title->setMinimumWidth(28 * fontMetrics().averageCharWidth());
    auto *description = new QPlainTextEdit;
    description->setTabChangesFocus(true);
    description->setFixedHeight(5 * description->fontMetrics().lineSpacing());
    auto *visibility = new QComboBox;
    visibility->addItem(tr("Private"), "private");
    visibility->addItem(tr("Public"), "public");
    visibility->addItem(tr("Collaborative"), "collaborative");
    form->addRow(tr("Playlist name:"), title);
    form->addRow(tr("Description"), description);
    form->addRow(tr("Visibility"), visibility);
    layout->addWidget(fields);
    fields->setVisible(!appending);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    auto *save = buttons->addButton(creating ? tr("Create") : tr("Save"), QDialogButtonBox::AcceptRole);
    auto *reload = buttons->addButton(tr("Reload"), QDialogButtonBox::ActionRole);
    auto *keep = buttons->addButton(tr("Keep repeats"), QDialogButtonBox::ActionRole);
    keep->setAutoDefault(false);
    keep->hide();
    save->setVisible(!appending);
    reload->hide();
    reload->setAutoDefault(false); // a repeated Return must not discard a conflicted draft
    save->setDefault(!appending);
    layout->addWidget(buttons);
    connect(buttons, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);

    QJsonObject before;
    QFutureWatcher<QJsonObject> watcher;
    bool pending = false;
    auto updateSave = [&] {
        save->setEnabled(!pending && fields->isEnabled() && !title->isReadOnly() &&
                         !title->text().trimmed().isEmpty() && (creating || !before.isEmpty()));
    };
    connect(title, &QLineEdit::textChanged, &dlg, updateSave);
    auto submit = [&](const QJsonObject &request, bool writing) {
        if (pending || listener != m_listenerGen || m_profileSwitching) return;
        pending = true;
        dlg.saving = writing;
        fields->setEnabled(false);
        buttons->button(QDialogButtonBox::Cancel)->setEnabled(!writing);
        reload->hide();
        save->setEnabled(false);
        status->setText(tr("Loading…"));
        status->show();
        const auto body = QJsonDocument(request).toJson(QJsonDocument::Compact);
        watcher.setFuture(QtConcurrent::run([key, body] {
            return QJsonDocument::fromJson(takeJson(DZPlaylistFormJSON(cstr(key), cstr(body)))).object();
        }));
    };
    QString token;
    connect(keep, &QPushButton::clicked, &dlg, [&] {
        if (pending || token.isEmpty()) return;
        keep->setEnabled(false);
        submit({{"action", "confirm"}, {"token", token}}, true);
    });
    auto read = [&] {
        if (!creating) submit({{"action", "details"}, {"id", playlist.id}}, false);
    };
    connect(reload, &QPushButton::clicked, &dlg, read);
    connect(save, &QPushButton::clicked, &dlg, [&] {
        if (!save->isEnabled() || pending || appending || !token.isEmpty()) return;
        // QPlainTextEdit normalizes line endings even when only visibility changed.
        const auto original = before.value("settings").toObject();
        const auto text = !creating && !description->document()->isModified()
            ? original.value("description").toString() : description->toPlainText();
        const QJsonObject settings{{"title", title->text()}, {"description", text},
                                   {"visibility", visibility->currentData().toString()}};
        QJsonObject request{{"action", creating ? "create" : "update"}, {"settings", settings}};
        if (!selection.isEmpty()) {
            request = selection;
            request.insert("action", "createWithTracks");
            request.insert("settings", settings);
        } else if (!creating) request.insert("before", before);
        submit(request, true);
    });

    QString message;
    connect(&watcher, &QFutureWatcher<QJsonObject>::finished, &dlg, [&] {
        const auto result = watcher.result();
        const auto state = result.value("status").toString();
        if (listener != m_listenerGen || key != m_listenerKey || m_profileSwitching || state == "listener") {
            dlg.done(QDialog::Rejected);
            return;
        }
        pending = false;
        const bool writing = dlg.saving;
        dlg.saving = false;
        buttons->button(QDialogButtonBox::Cancel)->setEnabled(true);
        if (!selection.isEmpty()) {
            const int repeats = result.value("repeats").toInt();
            const auto approval = result.value("token").toString();
            if (state == "duplicates" && token.isEmpty() && repeats > 0 && !approval.isEmpty()) {
                token = approval;
                fields->hide();
                save->hide();
                status->setText((appending ? playlist.name : title->text()) + "\n" +
                                tr("Repeated tracks: %1. Keep every occurrence in order?").arg(repeats));
                keep->show();
                auto *cancel = buttons->button(QDialogButtonBox::Cancel);
                cancel->setDefault(true);
                cancel->setFocus();
                return;
            }
            const auto id = result.value("id").toString();
            if (state == "created")
                message = tr("Playlist created. Check its tracks before adding them again.");
            else if (state == "changed")
                message = tr("The selection changed. Open the picker again.");
            else if (state == "readonly")
                message = tr("You can’t add tracks to this playlist.");
            else if (state == "unavailable" || state == "invalid")
                message = tr("Couldn’t load all the tracks.");
            else if (state != "ok" || !id.toULongLong() || (appending && id != playlist.id))
                message = tr("Check Playlists before trying again. Deezer didn’t confirm the change.");
            dlg.accept();
            return;
        }
        // The text stays selectable while a conflict blocks further writes.
        if (!before.isEmpty() && (state == "changed" || !writing || state == "readonly")) {
            title->setReadOnly(true);
            description->setReadOnly(true);
            visibility->setEnabled(false);
            fields->setEnabled(true);
        }
        if (state == "readonly") {
            status->setText(tr("Only the owner can edit this playlist."));
            return;
        }
        if (writing && state == "changed") {
            // Keep the draft and the snapshot together until the user chooses Reload.
            status->setText(tr("This playlist changed. Reload to replace your draft with the latest settings."));
            reload->show();
            reload->setFocus();
            return;
        }
        if (writing) {
            const QString id = result.value("id").toString();
            if (state != "ok" || !id.toULongLong() || (!creating && id != playlist.id))
                message = tr("Check Playlists before trying again. Deezer didn’t confirm the change.");
            dlg.accept();
            return;
        }
        const auto details = result.value("details").toObject();
        const auto settings = details.value("settings").toObject();
        const auto name = settings.value("title").toString();
        const int index = visibility->findData(settings.value("visibility").toString());
        if (state != "ok" || details.value("id").toString() != playlist.id ||
            details.value("ownerId").toString() != m_libraryUser || name.trimmed().isEmpty() ||
            name.size() > title->maxLength() || !settings.value("description").isString() || index < 0) {
            status->setText(tr("Couldn’t load playlist settings."));
            reload->show();
            reload->setFocus();
            return;
        }
        before = details;
        title->setReadOnly(false);
        description->setReadOnly(false);
        visibility->setEnabled(true);
        title->setText(name);
        description->setPlainText(settings.value("description").toString());
        visibility->setCurrentIndex(index);
        status->hide();
        fields->setEnabled(true);
        updateSave();
        title->setFocus();
    });
    dlg.resize(46 * fontMetrics().averageCharWidth(), dlg.sizeHint().height());
    if (appending) {
        auto request = selection;
        request.insert("action", "append");
        request.insert("id", playlist.id);
        submit(request, true);
    } else if (creating) {
        updateSave();
        title->setFocus();
    } else {
        read();
    }
    if (dlg.exec() != QDialog::Accepted) {
        if (!token.isEmpty()) {
            const QJsonObject cancel{{"action", "cancel"}, {"token", token}};
            const auto body = QJsonDocument(cancel).toJson(QJsonDocument::Compact);
            QtConcurrent::run([key, body] { takeJson(DZPlaylistFormJSON(cstr(key), cstr(body))); });
        }
        return;
    }
    if (listener != m_listenerGen || m_profileSwitching) return;
    if (m_libraryBusy) m_reloadLibrary = true;
    else loadPlaylists();
    if (!message.isEmpty()) QMessageBox::warning(this, dlg.windowTitle(), message);
    else if (appending) statusBar()->showMessage(tr("Added to \"%1\"").arg(playlist.name), 3000);
    else statusBar()->showMessage(creating ? tr("Playlist created") : tr("Playlist saved"), 3000);
}

void MainWindow::deletePlaylist(const Playlist &p) {
    const int listener = m_listenerGen;
    if (!owns(p)) return;
    if (!m_loggedIn || p.id.isEmpty())
        return;
    if (QMessageBox::question(this, tr("Delete Playlist"),
            tr("Delete \"%1\"? This cannot be undone.").arg(p.name))
        != QMessageBox::Yes)
        return;
    editPlaylist(listener, "delete", p.id.toUtf8(), {}, tr("Playlist deleted"),
                 tr("Couldn't delete playlist"));
}

// ---- lyrics + artist pages ------------------------------------------------

// Right-click menu shared by every track table: jump to the row's artist, show
// its lyrics, like it, or add it to a playlist. When the shared table is showing
// a playlist the profile may edit (its own, or a collaborative one), a "Remove
// from this playlist" entry appears too. src points at the QVector backing the
// table's rows.
void MainWindow::installTrackMenu(QTableWidget *table, QVector<Track> *src) {
    table->setContextMenuPolicy(Qt::CustomContextMenu);
    connect(table, &QWidget::customContextMenuRequested, this,
            [this, table, src](const QPoint &pos) {
                const int row = table->rowAt(pos.y());
                if (row < 0 || row >= src->size())
                    return;
                const Track t = src->at(row);
                if (t.isEpisode) {
                    QMenu menu(this);
                    QAction *copy = addCopyAction(&menu, QStringLiteral("episode"), t.id);
                    if (copy && menu.exec(table->viewport()->mapToGlobal(pos)) == copy)
                        copyPage(QStringLiteral("episode"), t.id);
                    return;
                }
                QMenu menu(this);
                addDetailActions(menu, t, table != m_trackTable || m_currentAlbumId.isEmpty());
                QAction *showLy = menu.addAction(tr("Show Lyrics"));
                QAction *radio  = menu.addAction(tr("Start radio"));
                menu.addSeparator();
                // Up-Next queue actions (mirror the engine queue too).
                QAction *playNext = menu.addAction(tr("Play next"));
                QAction *addQueue = menu.addAction(tr("Add to queue"));
                menu.addSeparator();
                const bool liked = m_likedIds.contains(t.id);
                QAction *like  = menu.addAction(liked ? tr("Remove from Liked Songs")
                                                      : tr("Add to Liked Songs"));
                QAction *addPl = menu.addAction(tr("Add to Playlist…"));
                menu.addSeparator();
                // Downloads are premium-only: show the entries always so they're
                // discoverable, but grey them out with a hint on Free plans.
                QAction *dl = menu.addAction(tr("Download"));
                QAction *dlOffline = menu.addAction(tr("Download for offline"));
                if (m_offlineIds.contains(t.id)) {
                    dlOffline->setEnabled(false);
                    dlOffline->setText(tr("Available offline"));
                }
                if (!m_premium) {
                    dl->setEnabled(false);
                    dl->setToolTip(tr("Requires a paid Deezer plan"));
                    if (dlOffline->isEnabled()) {
                        dlOffline->setEnabled(false);
                        dlOffline->setToolTip(tr("Requires a paid Deezer plan"));
                    }
                    menu.setToolTipsVisible(true);
                }
                const int request = m_listGen;
                const auto epoch = m_orderEpoch;
                QAction *move = nullptr;
                if (table == m_trackTable && m_canMove && m_currentPlaylistCanEdit &&
                    !m_currentPlaylistId.isEmpty() && !m_playlistForm && m_tableTracks.size() >= 2) {
                    if (repeatedSongs(m_tableTracks)) {
                        menu.addAction(tr("Moving songs is unavailable because this playlist has repeats."))->setEnabled(false);
                    } else {
                        move = menu.addAction(tr("Move song…"));
                    }
                }
                QAction *removePl = nullptr;
                if (table == m_trackTable && !m_currentPlaylistId.isEmpty() &&
                    m_currentPlaylistCanEdit)
                    removePl = menu.addAction(tr("Remove from this playlist"));
                const int listener = m_listenerGen;
                QAction *copy = addCopyAction(&menu, QStringLiteral("track"), t.id);
                QAction *chosen = menu.exec(table->viewport()->mapToGlobal(pos));
                if (!chosen || listener != m_listenerGen || m_profileSwitching) return;
                if (chosen == showLy)
                    openLyricsFor(t.id, t.name + QStringLiteral("   ·   ") + t.artistLine);
                else if (chosen == radio)
                    startTrackRadio(t.id);
                else if (chosen == playNext)
                    queueInsertNext(t);
                else if (chosen == addQueue)
                    queueAppend(t);
                else if (chosen == like)
                    likeTrack(t.id, !liked);
                else if (chosen == addPl)
                    addTrackToPlaylist(t);
                else if (chosen == dl)
                    openDownloads("track", t.id, t.name);
                else if (chosen == dlOffline)
                    downloadForOffline(t);
                else if (move && chosen == move && request == m_listGen && epoch == m_orderEpoch)
                    previewPlaylistMove(row);
                else if (removePl && chosen == removePl && request == m_listGen && epoch == m_orderEpoch)
                    removeFromCurrentPlaylist(t, row);
                else if (copy && chosen == copy)
                    copyPage(QStringLiteral("track"), t.id);
            });
}

QWidget *MainWindow::buildLyricsPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);

    auto *top = new QHBoxLayout;
    auto *back = backButton();
    connect(back, &QToolButton::clicked, this, &MainWindow::goBack);
    top->addWidget(back);
    m_lyricsTitle = new ElidedLabel(tr("Lyrics"));
    QFont tf = m_lyricsTitle->font();
    tf.setPointSize(tf.pointSize() + 4);
    tf.setBold(true);
    m_lyricsTitle->setFont(tf);
    top->addWidget(m_lyricsTitle, 1);
    v->addLayout(top);

    m_lyricsList = new QListWidget;
    m_lyricsList->setAccessibleName(tr("Lyrics"));
    m_lyricsList->setSelectionMode(QAbstractItemView::NoSelection);
    m_lyricsList->setWordWrap(true);
    m_lyricsList->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    connect(m_lyricsList, &QListWidget::itemClicked, this, [this](QListWidgetItem *it) {
        if (!style()->styleHint(QStyle::SH_ItemView_ActivateItemOnSingleClick, nullptr, m_lyricsList))
            playFromLine(it); // or the click activates the line as well
    });
    connect(m_lyricsList, &QListWidget::itemActivated, this, &MainWindow::playFromLine);
    v->addWidget(m_lyricsList, 1);
    return w;
}

QWidget *MainWindow::buildArtistPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);

    auto *top = new QHBoxLayout;
    auto *back = backButton();
    connect(back, &QToolButton::clicked, this, &MainWindow::goBack);
    top->addWidget(back);
    top->addStretch(1);
    v->addLayout(top);

    // Header: avatar + name + fan count.
    auto *head = new QHBoxLayout;
    m_artistAvatar = new QLabel;
    m_artistAvatar->setFixedSize(72, 72);
    m_artistAvatar->setScaledContents(true);
    m_artistAvatar->setPixmap(placeholderPix(72));
    head->addWidget(m_artistAvatar);
    auto *names = new QVBoxLayout;
    m_artistName = new ElidedLabel(tr("Artist"));
    QFont nf = m_artistName->font();
    nf.setPointSize(nf.pointSize() + 6);
    nf.setBold(true);
    m_artistName->setFont(nf);
    m_artistFans = new QLabel;
    names->addWidget(m_artistName);
    names->addWidget(m_artistFans);
    names->addStretch(1);
    head->addLayout(names, 1);
    // "Start radio" for this artist (DZArtistMixJSON → playMix).
    auto *radioBtn = new QPushButton(style()->standardIcon(QStyle::SP_MediaPlay),
                                     tr("Start radio"));
    connect(radioBtn, &QPushButton::clicked, this,
            [this] { startArtistRadio(m_currentArtistId); });
    head->addWidget(radioBtn, 0, Qt::AlignTop);
    auto *copyArtist = iconButton(theme::icon({"edit-copy"}), tr("Copy link"));
    connect(copyArtist, &QToolButton::clicked, this,
            [this] { copyPage(QStringLiteral("artist"), m_currentArtistId); });
    head->addWidget(copyArtist, 0, Qt::AlignTop);
    v->addLayout(head);

    m_artistTopTable = makeTrackTable(tr("Top Tracks"));
    connect(m_artistTopTable, &QTableWidget::cellActivated, this,
            [this](int row, int) { playFrom(m_artistTopTracks, row); });
    installTrackMenu(m_artistTopTable, &m_artistTopTracks);

    const QString types[] = {tr("Albums"), tr("EPs"), tr("Singles"), tr("Compilations")};
    for (int i = 0; i < kReleaseTypes; ++i) {
        m_releaseGrids[i] = coverGrid(types[i], 110);
        connect(m_releaseGrids[i], &QListWidget::itemActivated, this, [this, i](QListWidgetItem *it) {
            openAlbum(m_releases[i].at(m_releaseGrids[i]->row(it)));
        });
    }

    m_artistRelatedGrid = coverGrid(tr("Related Artists"), 110);
    connect(m_artistRelatedGrid, &QListWidget::itemActivated, this,
            [this](QListWidgetItem *it) {
                const int idx = it->data(Qt::UserRole).toInt();
                if (idx >= 0 && idx < m_artistRelated.size())
                    openArtist(m_artistRelated[idx].id);
            });
    for (QListWidget *grid : m_releaseGrids)
        installCardMenu(grid);
    installCardMenu(m_artistRelatedGrid);
    m_artistTabs = listTabs({m_artistTopTable, m_releaseGrids[0], m_releaseGrids[1],
                             m_releaseGrids[2], m_releaseGrids[3], m_artistRelatedGrid});
    connect(m_artistTabs, &QTabWidget::currentChanged, this, &MainWindow::fillReleases);
    v->addWidget(m_artistTabs, 1);
    return w;
}

// ---- charts page ----------------------------------------------------------

QWidget *MainWindow::buildChartsPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);
    auto *head = new QHBoxLayout;
    m_chartsBack = backButton();
    m_chartsBack->hide();
    connect(m_chartsBack, &QToolButton::clicked, this, &MainWindow::goBack);
    head->addWidget(m_chartsBack);
    m_chartsTitle = new ElidedLabel(tr("Charts"));
    QFont f = m_chartsTitle->font();
    f.setPointSize(f.pointSize() + 6);
    f.setBold(true);
    m_chartsTitle->setFont(f);
    head->addWidget(m_chartsTitle, 1);
    v->addLayout(head);
    v->addWidget(m_chartsFailed = failedLabel());

    m_chartsTrackTable = makeTrackTable(tr("Top Tracks"));
    connect(m_chartsTrackTable, &QTableWidget::cellActivated, this,
            [this](int row, int) { playFrom(m_chartsTracks, row); });
    installTrackMenu(m_chartsTrackTable, &m_chartsTracks);

    m_chartsResults = coverGrid(tr("Albums, Artists & Playlists"), 110);
    installCardMenu(m_chartsResults);
    connect(m_chartsResults, &QListWidget::itemActivated, this, [this](QListWidgetItem *it) {
        const int kind = it->data(Qt::UserRole).toInt();      // 0 album, 1 playlist, 2 artist
        const int idx  = it->data(Qt::UserRole + 1).toInt();
        if (kind == 0 && idx < m_chartsAlbums.size())
            openAlbum(m_chartsAlbums[idx]);
        else if (kind == 1 && idx < m_chartsPlaylists.size())
            openPlaylist(m_chartsPlaylists[idx]);
        else if (kind == 2 && idx < m_chartsArtists.size())
            openArtist(m_chartsArtists[idx].id);
    });
    m_chartsTabs = listTabs({m_chartsTrackTable, m_chartsResults});
    v->addWidget(m_chartsTabs, 1);
    connect(m_chartsTabs, &QTabWidget::currentChanged, this, &MainWindow::refreshLibraryActions);
    auto *actions = new QHBoxLayout; // under the lists: they must not move under a double click
    actions->addStretch(1);
    installLibraryAction(m_chartsResults, actions);
    v->addLayout(actions);
    return w;
}

// ---- podcasts pages -------------------------------------------------------

QWidget *MainWindow::buildPodcastsPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);
    auto *title = new QLabel(tr("Podcasts"));
    QFont f = title->font();
    f.setPointSize(f.pointSize() + 6);
    f.setBold(true);
    title->setFont(f);
    v->addWidget(title);

    auto *top = new QHBoxLayout;
    m_podcastSearchEdit = new QLineEdit;
    m_podcastSearchEdit->setPlaceholderText(tr("Search podcasts…"));
    m_podcastSearchEdit->setAccessibleName(tr("Search"));
    auto *btn = new QPushButton(tr("Search"));
    top->addWidget(m_podcastSearchEdit, 1);
    top->addWidget(btn);
    v->addLayout(top);

    auto *browse = new QHBoxLayout;
    auto *saved = new QPushButton(tr("My podcasts"));
    auto *latest = new QPushButton(tr("Latest episodes"));
    connect(saved, &QPushButton::clicked, this, &MainWindow::showSavedPodcasts);
    connect(latest, &QPushButton::clicked, this, &MainWindow::showLatestEpisodes);
    browse->addWidget(saved);
    browse->addWidget(latest);
    browse->addStretch();
    v->addLayout(browse);

    m_podcastGrid = coverGrid(tr("Podcasts"), 110);
    connect(m_podcastGrid, &QListWidget::itemActivated, this, [this](QListWidgetItem *it) {
        const int idx = it->data(Qt::UserRole).toInt();
        if (it->data(Qt::UserRole).isValid() && idx >= 0 && idx < m_podcasts.size())
            openPodcast(m_podcasts[idx]);
    });
    installCardMenu(m_podcastGrid);
    v->addWidget(m_podcastsFailed = failedLabel());
    v->addWidget(m_podcastGrid, 1);

    connect(btn, &QPushButton::clicked, this, &MainWindow::runPodcastSearch);
    connect(m_podcastSearchEdit, &QLineEdit::returnPressed, this, &MainWindow::runPodcastSearch);
    return w;
}

QWidget *MainWindow::buildPodcastEpisodesPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);

    auto *top = new QHBoxLayout;
    auto *back = backButton();
    connect(back, &QToolButton::clicked, this, &MainWindow::goBack);
    top->addWidget(back);
    m_podcastTitle = new ElidedLabel(tr("Episodes"));
    QFont tf = m_podcastTitle->font();
    tf.setPointSize(tf.pointSize() + 4);
    tf.setBold(true);
    m_podcastTitle->setFont(tf);
    top->addWidget(m_podcastTitle, 1);
    m_copyShow = iconButton(theme::icon({"edit-copy"}), tr("Copy link"));
    connect(m_copyShow, &QToolButton::clicked, this,
            [this] { copyPage(QStringLiteral("show"), m_currentPodcastId); });
    top->addWidget(m_copyShow);
    v->addLayout(top);
    auto *actions = new QHBoxLayout;
    m_followShow = new QPushButton(tr("Follow"));
    m_markEpisode = new QPushButton(tr("Mark as played"));
    auto *refresh = new QPushButton(tr("Refresh"));
    actions->addWidget(m_followShow);
    actions->addWidget(m_markEpisode);
    actions->addStretch();
    actions->addWidget(refresh);
    v->addLayout(actions);
    m_feedNotice = new QLabel;
    m_feedNotice->setWordWrap(true);
    m_feedNotice->setTextFormat(Qt::PlainText);
    m_feedNotice->hide();
    v->addWidget(m_feedNotice);
    connect(refresh, &QPushButton::clicked, this, &MainWindow::refreshPage);
    // A held activation may span a refresh or a keyboard row change.
    // Bind it to the displayed action, row and shelf before the release.
    for (auto *button : {m_followShow, m_markEpisode}) {
        connect(button, &QPushButton::pressed, this, [this, button] {
            button->setProperty("pressRequest", m_shelfRequest);
            button->setProperty("pressAction", button->property("action"));
            button->setProperty("pressEpisode", button->property("episode"));
        });
    }
    const auto stillDisplayed = [this](QPushButton *button) {
        return button->isEnabled() && button->property("pressRequest").toInt() == m_shelfRequest &&
               button->property("pressAction") == button->property("action") &&
               button->property("pressEpisode") == button->property("episode");
    };
    connect(m_followShow, &QPushButton::clicked, this, [this, stillDisplayed] {
        if (!stillDisplayed(m_followShow) || m_openShow.id.isEmpty()) return;
        const QJsonObject show{{"id", m_openShow.id}, {"name", m_openShow.name},
                               {"artworkUrl", m_openShow.artworkUrl}};
        requestPodcastShelf({{"action", m_followShow->property("action").toString()}, {"show", show}});
    });
    connect(m_markEpisode, &QPushButton::clicked, this, [this, stillDisplayed] {
        const auto id = m_markEpisode->property("episode").toString();
        if (!stillDisplayed(m_markEpisode) || id.isEmpty() || activeEpisode(id)) return;
        // A stop can commit between button press and the next poll. The old
        // toggle may now mean its opposite, so discard that click.
        if (m_progressVersion != DZPodcastProgressVersion()) {
            requestPodcastShelf({}, true);
            return;
        }
        requestPodcastShelf({{"action", m_markEpisode->property("action").toString()}, {"id", id}});
    });

    m_episodeList = new QListWidget;
    m_episodeList->setAccessibleName(tr("Episodes"));
    m_episodeList->setIconSize(QSize(48, 48));
    m_episodeList->setWordWrap(true);
    m_episodeList->setSelectionMode(QAbstractItemView::SingleSelection);
    connect(m_episodeList, &QListWidget::currentRowChanged, this, &MainWindow::updatePodcastActions);
    connect(m_episodeList, &QListWidget::itemActivated, this, [this](QListWidgetItem *it) {
        const int idx = it->data(Qt::UserRole).toInt();
        if (!it->data(Qt::UserRole).isValid() || idx < 0 || idx >= m_episodes.size() || m_profileSwitching) return;
        const auto &episode = m_episodes[idx];
        if (activeEpisode(episode.id)) {
            if (!m_episodeStarting && DZState() != 1) togglePause();
        } else {
            playEpisode(episode, episode.podcastName);
        }
        updatePodcastActions();
    });
    installCardMenu(m_episodeList);
    v->addWidget(m_episodesFailed = failedLabel());
    v->addWidget(m_episodeList, 1);
    return w;
}

// ---- history page (recently played + listening stats) ---------------------

QWidget *MainWindow::buildHistoryPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);

    auto *title = new QLabel(tr("Recently played"));
    QFont f = title->font();
    f.setPointSize(f.pointSize() + 6);
    f.setBold(true);
    title->setFont(f);
    v->addWidget(title);

    // Recently played — a normal track table (plays by id via playFrom), so it
    // gets the shared track context menu ("Start radio", "Show Lyrics", …) too.
    m_historyTable = makeTrackTable(tr("Recently played"));
    connect(m_historyTable, &QTableWidget::cellActivated, this,
            [this](int row, int) {
                if (row < 0 || row >= m_historyTracks.size())
                    return;
                const Track &t = m_historyTracks[row];
                if (t.isEpisode) {
                    // Podcast episode: replay via the standalone episode path.
                    // The engine enriches title/show/artwork + reports the real
                    // duration once the stream is prepared, so 0 duration is fine.
                    Episode e;
                    e.id    = t.id;
                    e.title = t.name;
                    playEpisode(e, t.artistLine); // artistLine = the show name
                } else {
                    playFrom(m_historyTracks, row);
                }
            });
    installTrackMenu(m_historyTable, &m_historyTracks);

    auto *stats = new QWidget;
    stats->setAccessibleName(tr("Listening stats"));
    auto *sv = new QVBoxLayout(stats);
    m_historyPeriod = new HistoryPeriod([this] { return m_listenerKey; });
    connect(m_historyPeriod, &HistoryPeriod::changed, this, &MainWindow::loadHistory);
    connect(this, &MainWindow::listenerChanging, m_historyPeriod, &HistoryPeriod::listenerChanging);
    connect(m_historyPeriod, &HistoryPeriod::exported, this, [this](const QString &path, bool ok) {
        statusBar()->showMessage((ok ? tr("Saved to %1") : tr("Couldn't save to %1")).arg(path), 6000);
    });
    sv->addWidget(m_historyPeriod);
    m_statsTotal = new QLabel;
    m_statsTotal->setWordWrap(true);
    sv->addWidget(m_statsTotal);

    // Two columns: top tracks (playable by id) | top artists (informational —
    // the stats carry an artist name but no id, so no navigation).
    auto *cols = new QHBoxLayout;
    auto *ttCol = new QVBoxLayout;
    ttCol->addWidget(new QLabel(tr("Top Tracks")));
    m_statsTopTracks = new QListWidget;
    m_statsTopTracks->setAccessibleName(tr("Top Tracks"));
    connect(m_statsTopTracks, &QListWidget::itemActivated, this,
            [this](QListWidgetItem *it) {
                const int idx = it->data(Qt::UserRole).toInt();
                if (idx >= 0 && idx < m_statsTrackList.size())
                    playFrom(m_statsTrackList, idx);
            });
    ttCol->addWidget(m_statsTopTracks);
    cols->addLayout(ttCol, 1);

    auto *taCol = new QVBoxLayout;
    taCol->addWidget(new QLabel(tr("Top Artists")));
    m_statsTopArtists = new QListWidget;
    m_statsTopArtists->setAccessibleName(tr("Top Artists"));
    m_statsTopArtists->setSelectionMode(QAbstractItemView::NoSelection);
    taCol->addWidget(m_statsTopArtists);
    cols->addLayout(taCol, 1);

    sv->addLayout(cols, 1);
    v->addWidget(listTabs({m_historyTable, stats}), 1);
    return w;
}

// Load the machine-local listening history (DZHistoryRecentJSON) + stats
// (DZHistoryStatsJSON over the chosen period) off the GUI thread, then populate
// the table + the two stat lists. Both are cheap local reads but are marshalled
// like every other DZ*JSON call for consistency.
void MainWindow::loadHistory() {
    if (!m_loggedIn)
        return;
    statusBar()->showMessage(tr("Loading…"));
    const int days = m_historyPeriod->days();
    const int listener = m_listenerGen;
    QtConcurrent::run([this, days, listener] {
        const QByteArray recentJson = takeJson(DZHistoryRecentJSON(100));
        const QByteArray statsJson  = takeJson(DZHistoryStatsJSON(days));
        QMetaObject::invokeMethod(this, [this, days, listener, recentJson, statsJson] {
            if (outdated(listener) || days != m_historyPeriod->days())
                return; // another period was chosen since

            // Recently played — build playable Track rows (id + display fields;
            // the entry carries no track length, so Duration shows 0:00 and the
            // engine reports the real duration once a row is played).
            m_historyTracks.clear();
            for (const QJsonValue &v : QJsonDocument::fromJson(recentJson).array()) {
                const QJsonObject o = v.toObject();
                Track t;
                t.id         = o.value("trackId").toString();
                t.name       = o.value("title").toString();
                t.artistLine = o.value("artist").toString();
                t.albumName  = o.value("album").toString();
                // kind=="episode" rows are podcast episodes — replayed via the
                // plain-stream episode path, not the encrypted track pipeline.
                t.isEpisode  = o.value("kind").toString() == QLatin1String("episode");
                if (!t.id.isEmpty())
                    m_historyTracks.push_back(t);
            }
            fillTrackTable(m_historyTable, m_historyTracks);

            // Stats — total listening time, top tracks (playable), top artists.
            const QJsonObject stats = QJsonDocument::fromJson(statsJson).object();
            const qint64 totalSec =
                static_cast<qint64>(stats.value("totalSeconds").toDouble());
            m_statsTotal->setText(tr("Listening time: %1h %2m")
                                      .arg(totalSec / 3600)
                                      .arg((totalSec % 3600) / 60));

            m_statsTrackList.clear();
            m_statsTopTracks->clear();
            for (const QJsonValue &v : stats.value("topTracks").toArray()) {
                const QJsonObject o = v.toObject();
                Track t;
                t.id         = o.value("trackId").toString();
                t.name       = o.value("title").toString();
                t.artistLine = o.value("artist").toString();
                auto *it = new QListWidgetItem(
                    t.name + QStringLiteral(" — ") + t.artistLine +
                    QStringLiteral("   ") +
                    tr("(%n play(s))", "", o.value("plays").toInt()));
                it->setData(Qt::UserRole, m_statsTrackList.size());
                m_statsTopTracks->addItem(it);
                m_statsTrackList.push_back(t);
            }
            if (m_statsTrackList.isEmpty())
                m_statsTopTracks->addItem(new QListWidgetItem(tr("No data yet.")));

            m_statsTopArtists->clear();
            const QJsonArray topArtists = stats.value("topArtists").toArray();
            for (const QJsonValue &v : topArtists) {
                const QJsonObject o = v.toObject();
                m_statsTopArtists->addItem(new QListWidgetItem(
                    o.value("artist").toString() + QStringLiteral("   ") +
                    tr("(%n play(s))", "", o.value("plays").toInt())));
            }
            if (topArtists.isEmpty())
                m_statsTopArtists->addItem(new QListWidgetItem(tr("No data yet.")));

            statusBar()->showMessage(
                tr("Recently played — %n track(s)", "", int(m_historyTracks.size())),
                3000);
        }, Qt::QueuedConnection);
    });
}

// ---- podcasts flow --------------------------------------------------------

void MainWindow::showSavedPodcasts() {
    if (!m_loggedIn || m_profileSwitching) return;
    ++m_gridRequest;
    ++m_episodeRequest;
    m_episodeLoading = false;
    m_savedShows = true;
    m_latestEpisodes = false;
    m_stack->setCurrentIndex(7);
    m_podcastSearchEdit->clear();
    m_podcastsFailed->hide();
    m_podcastGrid->clear();
    m_podcasts.clear();
    m_podcastGrid->addItem(tr("Loading…"));
    requestPodcastShelf();
}

void MainWindow::showLatestEpisodes() {
    if (!m_loggedIn || m_profileSwitching) return;
    ++m_episodeRequest;
    m_episodeLoading = false;
    m_latestEpisodes = true;
    m_openShow = {};
    m_currentPodcastName.clear();
    m_currentPodcastId.clear();
    m_podcastTitle->setText(tr("Latest episodes"));
    m_copyShow->hide();
    m_followShow->hide();
    m_episodesFailed->hide();
    if (m_stack->currentIndex() != 8)
        leavePage();
    m_stack->setCurrentIndex(8);
    m_episodeList->clear();
    m_episodes.clear();
    m_feedMissing = 0;
    m_feedNotice->setText(tr("Loading…"));
    m_feedNotice->show();
    requestPodcastShelf();
}

// A local edit returns the new shelf. If navigation overtakes it, wait for
// that reply before reading the destination. Never reissue a lost edit.
void MainWindow::requestPodcastShelf(QJsonObject edit, bool markersOnly) {
    if (!m_loggedIn || m_profileSwitching || m_listenerKey.isEmpty()) return;
    const bool saving = !edit.isEmpty();
    if (saving && m_shelfLoading) return;
    if (m_podcastSaving) {
        if (!saving) m_reloadPodcasts = true;
        return;
    }
    const auto owner = m_listenerKey;
    if (saving && m_podcastShelf.value("listener").toString() != QString::fromUtf8(owner)) return;
    // Sample before dispatch so a final save during a slow feed remains
    // visible to the poller. An edit does not consume that notification.
    if (!saving) m_progressVersion = DZPodcastProgressVersion();
    const bool feed = m_latestEpisodes && !saving && !markersOnly;
    if (!saving) edit.insert("action", feed ? "feed" : "library");
    const auto command = QJsonDocument(edit).toJson(QJsonDocument::Compact);
    const int generation = m_listenerGen, stamp = ++m_shelfRequest;
    m_podcastSaving = saving;
    m_shelfLoading = true;
    updatePodcastActions();
    auto *watcher = new QFutureWatcher<QJsonObject>(this);
    connect(watcher, &QFutureWatcher<QJsonObject>::finished, this, [this, watcher, generation, stamp, owner, feed, saving] {
        watcher->deleteLater();
        if (stamp != m_shelfRequest || generation != m_listenerGen || owner != m_listenerKey) return;
        m_podcastSaving = m_shelfLoading = false;
        if (m_profileSwitching) return;
        const auto reply = watcher->result();
        if (reply.value("listener").toString() != QString::fromUtf8(owner) ||
            !reply.value("shows").isArray() || !reply.value("episodes").isObject()) {
            m_podcastShelf = {};
            const bool noEpisodes = m_latestEpisodes && m_episodes.isEmpty();
            if (noEpisodes)
                m_episodesFailed->show();
            m_feedNotice->setText(tr("Couldn’t update podcasts"));
            m_feedNotice->setVisible(!noEpisodes);
            if (m_savedShows && m_podcasts.isEmpty()) {
                m_podcastGrid->clear();
                m_podcastsFailed->show();
            }
            statusBar()->showMessage(tr("Couldn’t update podcasts"), 5000);
        } else {
            // A marker edit has no feed. Preserve the original wire order so
            // reversing it also restores the order of same-day episodes.
            const auto priorFeed = m_podcastShelf.value("latest");
            m_podcastShelf = reply;
            if (!feed && m_latestEpisodes && priorFeed.isArray())
                m_podcastShelf.insert("latest", priorFeed);
            if (m_savedShows) {
                m_podcastsFailed->hide();
                renderPodcastGrid(reply.value("shows").toArray());
            }
            if (feed) {
                m_feedMissing = reply.value("missing").toInt();
                m_episodesFailed->hide();
            }
            // Also under another page, which would find "Loading…" on the way back.
            if (isOpen(8) && !m_episodeLoading && !m_reloadPodcasts && m_episodesFailed->isHidden())
                renderEpisodes();
        }
        updatePodcastActions();
        if (m_reloadPodcasts) {
            m_reloadPodcasts = false;
            requestPodcastShelf();
        }
    });
    watcher->setFuture(QtConcurrent::run([owner, command] {
        return QJsonDocument::fromJson(takeJson(DZPodcastLibraryJSON(cstr(owner), cstr(command)))).object();
    }));
}

bool MainWindow::activeEpisode(const QString &id) const {
    if (!m_currentIsEpisode || m_current.id != id || castingNow()) return false;
    if (m_episodeStarting) return true;
    const int state = DZState();
    return state >= 1 && state <= 3;
}

void MainWindow::updatePodcastActions() {
    const bool ready = !m_profileSwitching && !m_shelfLoading && !m_listenerKey.isEmpty() &&
        m_podcastShelf.value("listener").toString() == QString::fromUtf8(m_listenerKey);
    bool follows = false;
    for (const auto &row : m_podcastShelf.value("shows").toArray())
        if (row.toObject().value("id").toString() == m_currentPodcastId) follows = true;
    m_followShow->setText(follows ? tr("Unfollow") : tr("Follow"));
    m_followShow->setProperty("action", follows ? "unfollow" : "follow");
    m_followShow->setEnabled(ready && !m_currentPodcastId.isEmpty() && (follows || !m_openShow.name.isEmpty()));

    const int row = m_episodeList->currentRow();
    const QString id = row >= 0 && row < m_episodes.size() ? m_episodes[row].id : QString();
    const auto progress = m_podcastShelf.value("episodes").toObject().value(id).toObject();
    const bool played = progress.value("played").toBool();
    m_markEpisode->setText(played ? tr("Mark as unplayed") : tr("Mark as played"));
    m_markEpisode->setProperty("action", played ? "unplayed" : "played");
    m_markEpisode->setProperty("episode", id);
    m_markEpisode->setEnabled(ready && !id.isEmpty() && !activeEpisode(id) &&
                               m_progressVersion == DZPodcastProgressVersion());
}

void MainWindow::skipEpisode(int seconds) {
    if (castingNow() || m_profileSwitching || (DZState() != 2 && DZState() != 3)) return;
    if (!m_currentIsEpisode || m_episodeStarting) return;
    const auto id = m_current.id;
    const auto owner = m_listenerKey;
    QtConcurrent::run([seconds, id, owner] {
        const auto now = QJsonDocument::fromJson(takeJson(DZNowPlayingJSON())).object();
        if (owner.isEmpty() || takeJson(DZListenerKey()) != owner || now.value("id").toString() != id) return;
        const qint64 duration = DZDurationMS();
        const qint64 target = qMax<qint64>(0, DZPositionMS() + seconds * 1000);
        DZSeek(duration > 0 ? qMin(target, duration) : target);
    });
}

// Previous and Next, on the bar and in the menu. An episode has no neighbours.
void MainWindow::skipBack() {
    if (m_currentIsEpisode && !castingNow()) skipEpisode(-15);
    else prev();
}

void MainWindow::skipForward() {
    if (m_currentIsEpisode && !castingNow()) skipEpisode(30);
    else next();
}

void MainWindow::runPodcastSearch() {
    if (!m_loggedIn)
        return;
    const QString q = m_podcastSearchEdit->text().trimmed();
    if (q.isEmpty()) {
        showSavedPodcasts();
        return;
    }
    if (m_profileSwitching) return;
    m_podcastsFailed->hide();
    m_podcastGrid->clear();
    m_podcasts.clear();
    m_podcastGrid->addItem(tr("Searching…"));
    const int stamp = ++m_gridRequest;
    m_savedShows = false;
    statusBar()->showMessage(tr("Searching…"));
    const QByteArray qb = q.toUtf8();
    QtConcurrent::run([this, qb, stamp] {
        const QByteArray j = takeJson(DZSearchPodcastsJSON(cstr(qb)));
        QMetaObject::invokeMethod(this, [this, j, stamp] {
            if (stamp != m_gridRequest || m_profileSwitching || m_savedShows)
                return; // searched again meanwhile, or the saved shows are back
            if (jsonFailed(j)) {
                m_podcastGrid->clear();
                showFailed(m_podcastsFailed, true);
                return;
            }
            const QJsonObject obj = QJsonDocument::fromJson(j).object();
            renderPodcastGrid(obj.value("podcasts").toArray());
        }, Qt::QueuedConnection);
    });
}

void MainWindow::renderPodcastGrid(const QJsonArray &rows) {
    QVector<Podcast> shows;
    for (const QJsonValue &v : rows)
        shows.push_back(parsePodcast(v.toObject()));
    const auto same = [](const Podcast &a, const Podcast &b) {
        return a.id == b.id && a.name == b.name && a.artworkUrl == b.artworkUrl;
    };
    if (!shows.isEmpty() && std::equal(shows.cbegin(), shows.cend(), m_podcasts.cbegin(), m_podcasts.cend(), same))
        return; // found again as it was left
    m_podcasts = shows;
    m_podcastGrid->clear();
    for (int i = 0; i < m_podcasts.size(); ++i) {
        const Podcast &p = m_podcasts[i];
        auto *it = addCard(m_podcastGrid,
                           m_savedShows ? p.name : p.name + "\n" + tr("%n episode(s)", "", p.episodeCount),
                           p.artworkUrl);
        it->setData(Qt::UserRole, i);
        tagCard(it, QStringLiteral("show"), p.id, p.name);
    }
    if (m_podcasts.isEmpty()) m_podcastGrid->addItem(tr("No shows found"));
    if (m_stack->currentIndex() == 7)
        statusBar()->showMessage(
            tr("%n podcast(s)", "", int(m_podcasts.size())), 3000);
}

void MainWindow::openPodcast(const Podcast &p) {
    if (!m_loggedIn || m_profileSwitching || p.id.isEmpty()) return;
    ++m_gridRequest;
    m_openShow = p;
    m_latestEpisodes = false;
    m_copyShow->show();
    m_followShow->show();
    m_currentPodcastName = p.name;
    m_currentPodcastId = p.id;
    m_podcastTitle->setText(p.name.isEmpty() ? tr("Episodes") : p.name); // a link has no name
    leavePage();
    m_stack->setCurrentIndex(8); // podcast episodes page
    loadEpisodes();
}

void MainWindow::loadEpisodes() {
    if (m_profileSwitching || m_currentPodcastId.isEmpty()) return;
    const int stamp = ++m_episodeRequest;
    m_episodeLoading = true;
    m_feedNotice->hide();
    m_episodesFailed->hide();
    m_episodes.clear();
    m_episodeList->clear();
    m_episodeList->addItem(new QListWidgetItem(tr("Loading…")));
    statusBar()->showMessage(tr("Loading…"));
    requestPodcastShelf(); // what was played, and whether the show is followed
    const QByteArray idb = m_currentPodcastId.toUtf8();
    QtConcurrent::run([this, idb, stamp] {
        const QByteArray j = takeJson(DZPodcastEpisodesJSON(cstr(idb)));
        QMetaObject::invokeMethod(this, [this, j, stamp] {
            if (stamp != m_episodeRequest || m_profileSwitching)
                return; // another show was opened meanwhile
            m_episodeLoading = false;
            m_episodesFailed->setVisible(jsonFailed(j));
            if (jsonFailed(j)) {
                m_episodeList->clear();
                statusBar()->clearMessage();
                return;
            }
            const QJsonObject obj = QJsonDocument::fromJson(j).object();
            m_episodes.clear();
            for (const QJsonValue &v : obj.value("episodes").toArray()) {
                const auto episode = parseEpisode(v.toObject());
                if (!episode.id.isEmpty()) m_episodes.push_back(episode);
            }
            renderEpisodes();
        }, Qt::QueuedConnection);
    });
}

void MainWindow::renderEpisodes() {
    const auto progress = m_podcastShelf.value("episodes").toObject();
    const auto selected = m_episodeList->currentItem()
        ? m_episodeList->currentItem()->data(Qt::UserRole + 1).toString() : QString();
    if (m_latestEpisodes && m_podcastShelf.value("latest").isArray()) { // else what is there stays
        m_episodes.clear();
        for (const auto &row : m_podcastShelf.value("latest").toArray()) {
            auto episode = parseEpisode(row.toObject());
            if (!episode.id.isEmpty()) m_episodes.push_back(episode);
        }
        std::stable_sort(m_episodes.begin(), m_episodes.end(), [&progress](const Episode &a, const Episode &b) {
            const bool ap = progress.value(a.id).toObject().value("played").toBool();
            const bool bp = progress.value(b.id).toObject().value("played").toBool();
            return ap != bp ? !ap : a.releaseDate > b.releaseDate;
        });
    }
    // The markers come later than the episodes and change while one plays. The same
    // rows stay then: the list must not jump, nor lose the first half of a double click.
    bool same = m_episodeList->count() == m_episodes.size();
    for (int i = 0; same && i < m_episodes.size(); ++i)
        same = m_episodeList->item(i)->data(Qt::UserRole + 1).toString() == m_episodes[i].id;
    if (!same)
        m_episodeList->clear();
    for (int i = 0; i < m_episodes.size(); ++i) {
        const Episode &e = m_episodes[i];
        QString sub = e.releaseDate;
        if (m_latestEpisodes && !e.podcastName.isEmpty())
            sub = e.podcastName + (sub.isEmpty() ? QString() : QStringLiteral(" · ") + sub);
        if (e.durationMs > 0) {
            if (!sub.isEmpty())
                sub += QStringLiteral("   ·   ");
            sub += timeText(e.durationMs);
        }
        const auto marker = progress.value(e.id).toObject();
        const qint64 pos = marker.value("positionMs").toInteger();
        QString annotation;
        if (marker.value("played").toBool()) annotation = tr("Played");
        else if (pos > 0 && (e.durationMs <= 0 || pos < e.durationMs) && !activeEpisode(e.id))
            annotation = tr("Resume at %1").arg(timeText(pos));
        if (!annotation.isEmpty()) sub = annotation + (sub.isEmpty() ? QString() : QStringLiteral(" · ") + sub);
        const QString text = sub.isEmpty() ? e.title : e.title + "\n" + sub;
        auto *it = same ? m_episodeList->item(i) : addCard(m_episodeList, text, e.artworkUrl);
        it->setText(text);
        it->setData(Qt::UserRole, i);
        it->setData(Qt::UserRole + 1, e.id);
        tagCard(it, QStringLiteral("episode"), e.id, e.title);
        if (!same && selected == e.id) m_episodeList->setCurrentItem(it);
    }
    if (!m_episodes.isEmpty() && !m_episodeList->currentItem())
        m_episodeList->setCurrentRow(0);
    if (m_episodes.isEmpty() && (!m_latestEpisodes || !m_feedMissing))
        m_episodeList->addItem(new QListWidgetItem(tr("No episodes.")));
    if (m_stack->currentIndex() == 8)
        statusBar()->showMessage(
            tr("%n episode(s)", "", int(m_episodes.size())), 3000);
    const bool missing = m_latestEpisodes && m_feedMissing > 0;
    if (missing)
        m_feedNotice->setText(tr("Some shows couldn’t load. Refresh to try again."));
    if (m_shelfLoading || !m_podcastShelf.isEmpty()) // else it says that this failed
        m_feedNotice->setVisible(missing);
    updatePodcastActions();
}

// Episodes use the plain-stream path (DZPlayEpisode), not the encrypted track
// pipeline, so they sit outside the queue: clearing it makes next/prev and
// auto-advance no-ops while the episode plays.
void MainWindow::playEpisode(const Episode &e, const QString &showName) {
    if (!m_loggedIn || m_profileSwitching || e.id.isEmpty() || deviceRefusesSongs())
        return;
    ++m_mixGen;
    m_queue.clear();
    m_queueIndex = -1;
    syncQueueToEngine(); // clear the engine queue too (episodes sit outside it)
    Track t;
    t.id         = e.id;
    t.name       = e.title;
    t.artistLine = showName.isEmpty() ? m_currentPodcastName : showName;
    t.artworkUrl = e.artworkUrl;
    t.durationMs = e.durationMs;
    m_current    = t;
    m_hasCurrent = true;
    m_currentIsEpisode = true;
    setNowPlaying(t);
    m_seek->setRange(0, seekSeconds(e.durationMs));
    m_seek->setValue(0);
    m_posLabel->setText("0:00");
    m_durLabel->setText(timeText(e.durationMs));
    const QByteArray id = e.id.toUtf8();
    const qint64 dur = e.durationMs;
    startEpisode(id, dur);
}

// Do not let the previous song's polling snapshot replace a resolving episode.
// Keep marker changes locked until the native start has returned.
void MainWindow::startEpisode(const QByteArray &id, qint64 duration) {
    const auto owner = m_listenerKey;
    const auto token = m_playGen;
    m_episodeStarting = true;
    updatePodcastActions();
    auto *watcher = new QFutureWatcher<int>(this);
    connect(watcher, &QFutureWatcher<int>::finished, this, [this, watcher, token] {
        watcher->deleteLater();
        if (token != m_playGen) return;
        m_episodeStarting = false;
        if (!watcher->result()) // it stays the current one, for Retry
            statusBar()->showMessage(tr("Couldn't play this track"), 4000);
        updatePodcastActions();
    });
    watcher->setFuture(QtConcurrent::run([id, duration, owner] {
        if (owner.isEmpty() || takeJson(DZListenerKey()) != owner) return 0;
        return DZPlayEpisode(cstr(id), duration);
    }));
}

void MainWindow::playLinkedEpisode(const QString &id) {
    if (!m_loggedIn || id.isEmpty() || deviceRefusesSongs())
        return;
    m_queue.clear();
    m_queueIndex = -1;
    syncQueueToEngine(); // episodes sit outside the queue, same as playEpisode
    Track t;
    t.id = id;
    m_current = t;
    m_hasCurrent = true;
    m_currentIsEpisode = true;
    setNowPlaying(t);
    m_seek->setRange(0, 1);
    m_seek->setValue(0);
    m_posLabel->setText(QStringLiteral("0:00"));
    m_durLabel->setText(timeText(0));
    const QByteArray idb = id.toUtf8();
    startEpisode(idb, 0);
}

// ---- lyrics flow ----------------------------------------------------------

// Transport "Lyrics" button: the lyrics follow whatever is playing.
void MainWindow::openLyrics() {
    // When routed via Connect, the remote device owns the queue — ask the engine
    // for the authoritative now-playing rather than relying on m_current, which
    // might lag behind or reflect the last local track.
    if (char *c = DZConnectedDevice()) {
        const bool remote = (*c != '\0');
        DZFree(c);
        if (remote) {
            const QByteArray npJson = takeJson(DZNowPlayingJSON());
            Track np;
            if (!npJson.isEmpty())
                np = parseTrack(QJsonDocument::fromJson(npJson).object());
            if (np.id.isEmpty()) {
                statusBar()->showMessage(
                    tr("Nothing is playing on the remote device"), 3000);
                return;
            }
            m_lyricsFollowsPlayback = true;
            if (m_stack->currentIndex() != 4)
                leavePage();
            m_stack->setCurrentIndex(4);
            loadLyrics(np.id,
                       np.name + QStringLiteral("   ·   ") + np.artistLine);
            return;
        }
    }
    // Local path: use the known current track.
    if (!m_hasCurrent) {
        statusBar()->showMessage(tr("Nothing is playing"), 3000);
        return;
    }
    m_lyricsFollowsPlayback = true;
    if (m_stack->currentIndex() != 4)
        leavePage();
    m_stack->setCurrentIndex(4);
    loadLyrics(m_current.id,
               m_current.name + QStringLiteral("   ·   ") + m_current.artistLine);
}

// Context-menu "Show Lyrics": a specific, possibly-not-playing track. These do
// not auto-refresh when the playing track changes.
void MainWindow::openLyricsFor(const QString &trackId, const QString &title) {
    if (!m_loggedIn || trackId.isEmpty())
        return;
    m_lyricsFollowsPlayback = false;
    if (m_stack->currentIndex() != 4)
        leavePage();
    m_stack->setCurrentIndex(4);
    loadLyrics(trackId, title);
}

// Fetch (or serve from cache) the lyrics for a track and render them.
void MainWindow::loadLyrics(const QString &trackId, const QString &title) {
    m_lyricsRequestedId = trackId;
    m_lyricsTitle->setText(title);

    const auto it = m_lyricsCache.constFind(trackId);
    if (it != m_lyricsCache.constEnd()) {
        renderLyrics(trackId, title, it.value()); // cached — no network
        return;
    }

    // Cache miss: show a placeholder, fetch on a worker (DZLyricsJSON is network).
    m_lyricsList->clear();
    m_lyricsTimes.clear();
    m_lyricsActiveRow = -1;
    m_lyricsIsSynced  = false;
    m_lyricsShownId.clear();
    m_lyricsList->addItem(new QListWidgetItem(tr("Loading…")));

    const int gen = ++m_lyricsGen;
    const QByteArray idb = trackId.toUtf8();
    QtConcurrent::run([this, idb, trackId, title, gen] {
        const LyricsData d = parseLyrics(takeJson(DZLyricsJSON(cstr(idb))));
        QMetaObject::invokeMethod(this, [this, trackId, title, d, gen] {
            if (gen != m_lyricsGen)
                return; // a newer lyrics request superseded this one
            m_lyricsCache.insert(trackId, d);
            renderLyrics(trackId, title, d);
        }, Qt::QueuedConnection);
    });
}

void MainWindow::renderLyrics(const QString &trackId, const QString &title,
                              const LyricsData &d) {
    m_lyricsTitle->setText(title);
    m_lyricsList->clear();
    m_lyricsTimes.clear();
    m_lyricsActiveRow = -1;
    m_lyricsShownId   = trackId;
    m_lyricsIsSynced  = d.isSynced && !d.lines.isEmpty();

    if (m_lyricsIsSynced) {
        for (const LyricsLine &ln : d.lines) {
            auto *item = new QListWidgetItem(
                ln.text.isEmpty() ? QStringLiteral(" ") : ln.text);
            item->setTextAlignment(Qt::AlignHCenter | Qt::AlignVCenter);
            m_lyricsList->addItem(item);
            m_lyricsTimes.push_back(ln.timeMs);
        }
        updateLyricsHighlight(DZPositionMS()); // set the active line right away
        return;
    }

    const QString plain = d.plain.trimmed();
    if (plain.isEmpty()) {
        m_lyricsList->addItem(
            new QListWidgetItem(tr("No lyrics available.")));
        return;
    }
    const QStringList lines = plain.split('\n');
    for (const QString &line : lines) {
        auto *item = new QListWidgetItem(line);
        item->setTextAlignment(Qt::AlignHCenter | Qt::AlignVCenter);
        m_lyricsList->addItem(item);
    }
}

// A click on a synced line, or Enter, plays the song from there. The page can
// also show the lyrics of a song that is not playing.
void MainWindow::playFromLine(QListWidgetItem *line) {
    const int row = m_lyricsList->row(line);
    if (!m_lyricsIsSynced || row >= m_lyricsTimes.size() || !m_hasCurrent ||
        m_lyricsShownId != m_current.id)
        return;
    const qint64 ms = m_lyricsTimes[row];
    QtConcurrent::run([ms] { DZSeek(ms); }); // blocks when routed to a Connect device
    if (m_mpris)
        m_mpris->notifySeeked(ms);
}

// Highlight the last synced line whose start time has passed, and scroll to it.
// Driven by the existing UI tick (same timer that advances the seek bar).
void MainWindow::updateLyricsHighlight(qint64 posMs) {
    if (!m_lyricsIsSynced || m_lyricsTimes.isEmpty())
        return;
    int active = -1; // stays so for the lyrics of a song that is not playing
    for (int i = 0; m_lyricsShownId == m_current.id && i < m_lyricsTimes.size(); ++i) {
        if (m_lyricsTimes[i] <= posMs)
            active = i;
        else
            break;
    }
    if (active == m_lyricsActiveRow)
        return;

    if (m_lyricsActiveRow >= 0 && m_lyricsActiveRow < m_lyricsList->count()) {
        markActive(m_lyricsList->item(m_lyricsActiveRow), false);
    }
    m_lyricsActiveRow = active;
    if (active >= 0 && active < m_lyricsList->count()) {
        QListWidgetItem *it = m_lyricsList->item(active);
        markActive(it, true);
        m_lyricsList->scrollToItem(it, QAbstractItemView::PositionAtCenter);
    }
}

// ---- artist flow ----------------------------------------------------------

void MainWindow::openArtistForCurrent() {
    // When routed via Connect, the remote device owns the queue — ask the engine
    // for the authoritative now-playing (which now carries "artistId") rather than
    // relying on m_current, which might lag or reflect the last local track.
    if (char *c = DZConnectedDevice()) {
        const bool remote = (*c != '\0');
        DZFree(c);
        if (remote) {
            const QByteArray npJson = takeJson(DZNowPlayingJSON());
            Track np;
            if (!npJson.isEmpty())
                np = parseTrack(QJsonDocument::fromJson(npJson).object());
            if (np.id.isEmpty()) {
                statusBar()->showMessage(
                    tr("Nothing is playing on the remote device"), 3000);
                return;
            }
            if (np.artistId.isEmpty()) {
                statusBar()->showMessage(
                    tr("Artist unavailable for this track"), 3000);
                return;
            }
            openArtist(np.artistId);
            return;
        }
    }
    // Local path: use the known current track.
    if (!m_hasCurrent) {
        statusBar()->showMessage(tr("Nothing is playing"), 3000);
        return;
    }
    if (m_current.artistId.isEmpty()) {
        statusBar()->showMessage(
            tr("Artist unavailable for this track"), 3000);
        return;
    }
    openArtist(m_current.artistId);
}

// The one that plays, here or on the connected device.
void MainWindow::openAlbumForCurrent() {
    Track t;
    if (castingNow())
        t = parseTrack(QJsonDocument::fromJson(takeJson(DZNowPlayingJSON())).object());
    else if (m_hasCurrent)
        t = m_current;
    if (t.id.isEmpty())
        statusBar()->showMessage(tr("Nothing is playing"), 3000);
    else
        goToAlbum(t.id);
}

void MainWindow::openArtist(const QString &artistId) {
    if (!m_loggedIn || artistId.isEmpty())
        return;
    if (m_stack->currentIndex() != 5 || artistId != m_currentArtistId)
        leavePage();
    showArtist(artistId);
}

void MainWindow::showArtist(const QString &artistId) {
    m_currentArtistId = artistId; // drives the artist-page "Start radio" button
    m_stack->setCurrentIndex(5);
    statusBar()->showMessage(tr("Loading…"));

    // Reset the page to a loading state.
    m_artistTabs->setCurrentIndex(0);
    m_artistName->setText(tr("Loading…"));
    m_artistFans->clear();
    m_artistAvatar->setPixmap(placeholderPix(72));
    m_artistTopTracks.clear();
    m_artistTopTable->clearContents();
    m_artistTopTable->setRowCount(0);
    for (int type = 0; type < kReleaseTypes; ++type)
        setReleases(type, {});
    m_artistRelated.clear();
    m_artistRelatedGrid->clear();

    QtConcurrent::run([this, artistId, listener = m_listenerGen] {
        const QByteArray j = takeJson(DZArtistProfileJSON(cstr(artistId.toUtf8())));
        QMetaObject::invokeMethod(this, [this, j, artistId, listener] {
            if (listener == m_listenerGen && artistId == m_currentArtistId) // else another artist was opened meanwhile
                renderArtist(j);
        }, Qt::QueuedConnection);
    });
}

void MainWindow::renderArtist(const QByteArray &json) {
    const QJsonObject obj = QJsonDocument::fromJson(json).object();
    if (obj.contains("error")) {
        m_artistName->setText(tr("Artist unavailable"));
        statusBar()->showMessage(tr("Couldn't load artist"), 3000);
        return;
    }

    const ArtistInfo info = parseArtistInfo(obj.value("artist").toObject());
    m_artistName->setText(info.name.isEmpty() ? tr("Artist") : info.name);
    m_artistFans->setText(info.nbFans > 0
        ? tr("%n fan(s)", "", info.nbFans)
        : QString());
    m_artistAvatar->setPixmap(placeholderPix(72));
    if (!info.artworkUrl.isEmpty())
        fetchImage(info.artworkUrl, [this, id = m_currentArtistId](const QImage &img) {
            if (img.isNull() || id != m_currentArtistId)
                return; // or another artist was opened meanwhile
            m_artistAvatar->setPixmap(QPixmap::fromImage(img).scaled(
                72, 72, Qt::KeepAspectRatio, Qt::SmoothTransformation));
        });

    // Top tracks — playable through the shared play path.
    m_artistTopTracks.clear();
    for (const QJsonValue &v : obj.value("top").toArray())
        m_artistTopTracks.push_back(parseTrack(v.toObject()));
    fillTrackTable(m_artistTopTable, m_artistTopTracks);

    // Albums — open through the existing album-tracks path.
    QVector<Album> albums;
    for (const QJsonValue &v : obj.value("albums").toArray())
        albums.push_back(parseAlbum(v.toObject()));
    setReleases(0, albums);
    loadReleases(m_currentArtistId);

    // Related artists — clicking opens that artist's page (recurses).
    m_artistRelated.clear();
    m_artistRelatedGrid->clear();
    for (const QJsonValue &v : obj.value("related").toArray())
        m_artistRelated.push_back(parseArtistInfo(v.toObject()));
    for (int i = 0; i < m_artistRelated.size(); ++i) {
        const ArtistInfo &ar = m_artistRelated[i];
        auto *it = addCard(m_artistRelatedGrid, ar.name, ar.artworkUrl);
        it->setData(Qt::UserRole, i);
        tagCard(it, QStringLiteral("artist"), ar.id, ar.name);
    }

    statusBar()->showMessage(info.name, 3000);
}

// ---- track table fill + async art ----------------------------------------

// Row title as shown everywhere: the explicit "E" badge, plus a leading "saved
// offline" glyph (⤓) when the track is available offline.
QString MainWindow::displayTitle(const Track &t) const {
    QString s = badgedTitle(t);
    if (m_offlineIds.contains(t.id))
        s = QString::fromUtf8("\xE2\xA4\x93 ") + s; // ⤓ U+2913 downwards-to-bar
    return s;
}

// The same title for a screen reader, with the marks as words.
QString MainWindow::spokenTitle(const Track &t) const {
    QStringList parts{t.name};
    if (t.isExplicit)
        parts << tr("Explicit");
    if (m_offlineIds.contains(t.id))
        parts << tr("Available offline");
    return parts.join(QStringLiteral(", "));
}

// What a row of a track table shows about its song: playing (bold, in the accent
// color), saved offline, and a heart next to the duration when it is liked.
void MainWindow::markRow(QTableWidget *table, int row, const Track &t) {
    QTableWidgetItem *title = table->item(row, 0), *time = table->item(row, 3);
    if (!title || !time)
        return;
    const bool playing = m_hasCurrent && t.id == m_current.id && t.isEpisode == m_currentIsEpisode;
    const bool liked   = !t.isEpisode && m_likedIds.contains(t.id);
    title->setText(displayTitle(t));
    QFont f = title->font();
    f.setBold(playing);
    title->setFont(f);
    title->setForeground(playing ? QBrush(theme::accentText()) : QBrush());
    QString spoken = spokenTitle(t);
    if (liked)
        spoken += QStringLiteral(", ") + tr("Liked Songs");
    title->setData(Qt::AccessibleTextRole, playing ? tr("Now playing: %1").arg(spoken) : spoken);
    // The history does not know how long a song is.
    const QString length = t.durationMs > 0 ? timeText(t.durationMs) : QStringLiteral("—");
    time->setText(liked ? QString::fromUtf8("\xE2\x99\xA5\xEF\xB8\x8E  ") + length : length); // ♥
    time->setData(Qt::AccessibleTextRole, length); // the title has said it
}

// Marks the rows of every filled track table, in place: no cover is loaded again.
void MainWindow::refreshRowMarks() {
    const std::pair<QTableWidget *, const QVector<Track> *> tables[] = {
        {m_trackTable, &m_tableTracks},
        {m_searchTrackTable, &m_searchTracks},
        {m_artistTopTable, &m_artistTopTracks},
        {m_chartsTrackTable, &m_chartsTracks},
        {m_historyTable, &m_historyTracks},
    };
    for (const auto &[table, tracks] : tables)
        for (int i = 0; table && i < qMin(table->rowCount(), int(tracks->size())); ++i)
            markRow(table, i, tracks->at(i));
    if (m_flowPage)
        m_flowPage->markRows();
}

// The rows before `from` are there already.
void MainWindow::fillTrackTable(QTableWidget *table, const QVector<Track> &tracks, int from) {
    if (table == m_trackTable) {
        retirePlaylistOrder();
        m_canMove = false; // who fills it knows better
    }
    const int row = table->currentRow();
    table->setRowCount(from); // not clearContents(): covers on their way must lose their row
    table->setRowCount(tracks.size());
    for (int i = from; i < tracks.size(); ++i) {
        const Track &t = tracks[i];
        auto *title = new QTableWidgetItem;
        title->setIcon(placeholderIcon());
        table->setItem(i, 0, title);
        table->setItem(i, 1, new QTableWidgetItem(t.artistLine));
        table->setItem(i, 2, new QTableWidgetItem(t.albumName));
        auto *dur = new QTableWidgetItem;
        dur->setTextAlignment(Qt::AlignRight | Qt::AlignVCenter);
        table->setItem(i, 3, dur);
        markRow(table, i, t);
        fetchCover(t.artworkUrl, table->model()->index(i, 0), 40);
    }
    if (from == 0 && row >= 0 && row < tracks.size())
        table->setCurrentCell(row, 0);
}

// Adds a cover with its text to a grid or list; the picture follows.
QListWidgetItem *MainWindow::addCard(QListWidget *list, const QString &text, const QString &artUrl) {
    const int size = list->iconSize().width();
    auto *it = new QListWidgetItem(QIcon(placeholderPix(size)), text);
    if (list->viewMode() == QListView::IconMode)
        it->setTextAlignment(Qt::AlignHCenter | Qt::AlignTop);
    list->addItem(it);
    fetchCover(artUrl, list->model()->index(list->count() - 1, 0), size);
    return it;
}

// Puts a cover on a row once it is here. The page may have been left meanwhile,
// it is drawn for the way back; if the list was filled again, its row is gone.
// The worker only gets a number: the last copy of an index must go on this thread.
void MainWindow::fetchCover(const QString &url, const QModelIndex &index, int size) {
    if (url.isEmpty())
        return;
    const int id = ++m_coverId;
    m_covers.insert(id, index);
    fetchImage(url, [this, id, size](const QImage &img) {
        const QPersistentModelIndex row = m_covers.take(id);
        if (row.isValid() && !img.isNull())
            const_cast<QAbstractItemModel *>(row.model())->setData(
                row, QIcon(QPixmap::fromImage(img).scaled(size, size, Qt::KeepAspectRatio,
                                                          Qt::SmoothTransformation)),
                Qt::DecorationRole);
    });
}

// Download bytes on a worker (DZFetch + QImage::fromData are reentrant), then
// apply on the GUI thread. The picture is null when there is none, and apply has
// to check that it is still wanted.
void MainWindow::fetchImage(const QString &url, std::function<void(const QImage &)> apply) {
    const QByteArray u = url.toUtf8();
    if (m_artPool.maxThreadCount() > 4)
        m_artPool.setMaxThreadCount(4); // keep the global pool free for play/browse
    QtConcurrent::run(&m_artPool, [this, u, apply] {
        int len = 0;
        unsigned char *p = DZFetch(cstr(u), &len);
        QImage img;
        if (p) {
            if (len > 0)
                img = QImage::fromData(reinterpret_cast<const uchar *>(p), len);
            DZFreeBytes(p);
        }
        QMetaObject::invokeMethod(this, [apply, img] { apply(img); }, Qt::QueuedConnection);
    });
}

// ---- engine queue sync ----------------------------------------------------

// Mirror the whole GUI queue to the engine (DZQueueSet) and align its cursor to
// the playing row (DZQueueSetIndex). Called on every queue (re)build. Both are
// cheap, local engine-state writes (no network / no remote forward — DZQueueSet
// only parses the array and swaps an in-memory slice), so they run directly on
// the GUI thread like DZSetGapless, keeping the engine cursor in lock-step with
// what is audible. The wire shape matches every list call
// ({id,name,durationMs,artistLine,artistId,artists:[{id,name}],albumName,
// artworkUrl,explicit}); js is a named local so it outlives the copying call.
void MainWindow::syncQueueToEngine() {
    m_flowPage->retire();
    // DZQueueSet writes this window's list. It does not forward, so calling it
    // while casting keeps the album that Next walks and does not replace the peer.
    m_queuePushInFlight = true;
    QJsonArray arr;
    for (const Track &t : m_queue)
        arr.push_back(trackToJsonObj(t));
    const QByteArray js = QJsonDocument(arr).toJson(QJsonDocument::Compact);
    DZQueueSet(cstr(js));
    DZQueueSetIndex(m_queueIndex);
    if (!castingNow())
        m_seenQueueVersion = static_cast<qint64>(DZQueueVersion());
    m_queuePushInFlight = false;
}

// Realign just the engine queue cursor after an index-only change (next / prev /
// repeat-one), without re-sending the queue contents.
void MainWindow::syncQueueIndex() {
    DZQueueSetIndex(m_queueIndex);
}

// ---- Up-Next queue editor (right dock) ------------------------------------

// Build the "Up Next" dock: the queue list (double-click to jump, context menu
// for play/move/remove/offline) plus a header Clear and footer move/remove
// buttons acting on the selected row. Added to the right dock area; visible by
// default (toggle via the transport button, the View menu or the title-bar X).
void MainWindow::buildQueueDock() {
    m_queueDock = new QDockWidget(tr("Up Next"), this);
    m_queueDock->setObjectName(QStringLiteral("queueDock")); // for saveState()
    m_queueDock->setAllowedAreas(Qt::LeftDockWidgetArea | Qt::RightDockWidgetArea);

    auto *panel = new QWidget;
    auto *v = new QVBoxLayout(panel);
    v->setContentsMargins(8, 8, 8, 8);
    v->setSpacing(6);

    auto *head = new QHBoxLayout;
    auto *title = new QLabel(tr("Up Next"));
    QFont tf = title->font();
    tf.setBold(true);
    title->setFont(tf);
    head->addWidget(title);
    head->addStretch(1);
    auto *clearBtn = new QToolButton;
    clearBtn->setText(tr("Clear"));
    clearBtn->setAutoRaise(true);
    clearBtn->setToolTip(tr("Clear the upcoming tracks"));
    connect(clearBtn, &QToolButton::clicked, this, &MainWindow::queueClear);
    head->addWidget(clearBtn);
    v->addLayout(head);

    m_queueList = new QListWidget;
    m_queueList->setAccessibleName(tr("Up Next"));
    m_queueList->setSelectionMode(QAbstractItemView::SingleSelection);
    m_queueList->setWordWrap(false);
    // Double-click (or Enter) a row to jump straight to it.
    connect(m_queueList, &QListWidget::itemActivated, this, [this](QListWidgetItem *it) {
        queueJumpTo(it->data(Qt::UserRole).toInt());
    });
    // Row context menu.
    m_queueList->setContextMenuPolicy(Qt::CustomContextMenu);
    connect(m_queueList, &QWidget::customContextMenuRequested, this,
            [this](const QPoint &pos) {
                QListWidgetItem *it = m_queueList->itemAt(pos);
                if (!it)
                    return;
                const int r = it->data(Qt::UserRole).toInt();
                const QVector<Track> &rows = shownQueue();
                if (r < 0 || r >= rows.size())
                    return;
                const Track t = rows[r];
                if (t.isEpisode) {
                    QMenu menu(this);
                    QAction *copy = addCopyAction(&menu, QStringLiteral("episode"), t.id);
                    if (copy && menu.exec(m_queueList->viewport()->mapToGlobal(pos)) == copy)
                        copyPage(QStringLiteral("episode"), t.id);
                    return;
                }
                QMenu menu(this);
                QAction *play = menu.addAction(tr("Play now"));
                QAction *up   = menu.addAction(tr("Move up"));
                QAction *down = menu.addAction(tr("Move down"));
                up->setEnabled(r > 0);
                down->setEnabled(r < rows.size() - 1);
                QAction *rem  = menu.addAction(tr("Remove from queue"));
                rem->setEnabled(r != shownQueueIndex()); // never yank the playing track
                menu.addSeparator();
                addDetailActions(menu, t);
                menu.addSeparator();
                QAction *copy = addCopyAction(&menu, QStringLiteral("track"), t.id);
                QAction *off = menu.addAction(tr("Download for offline"));
                if (m_offlineIds.contains(t.id)) {
                    off->setEnabled(false);
                    off->setText(tr("Available offline"));
                } else if (!m_premium) {
                    off->setEnabled(false);
                    off->setToolTip(tr("Requires a paid Deezer plan"));
                    menu.setToolTipsVisible(true);
                }
                const int listener = m_listenerGen;
                QAction *chosen = menu.exec(m_queueList->viewport()->mapToGlobal(pos));
                if (listener != m_listenerGen)
                    return; // the rows are gone
                if (chosen == play)       queueJumpTo(r);
                else if (chosen == up)    queueMove(r, r - 1);
                else if (chosen == down)  queueMove(r, r + 1);
                else if (chosen == rem)   queueRemoveAt(r);
                else if (chosen == off)   downloadForOffline(t);
                else if (copy && chosen == copy)
                    copyPage(QStringLiteral("track"), t.id);
            });
    v->addWidget(m_queueList, 1);

    auto *foot = new QHBoxLayout;
    auto *upBtn   = iconButton(theme::icon({"go-up", "arrow-up"}), tr("Move up"));
    auto *downBtn = iconButton(theme::icon({"go-down", "arrow-down"}), tr("Move down"));
    auto *remBtn  = iconButton(theme::icon({"list-remove", "edit-delete"}),
                               tr("Remove from queue"));
    connect(upBtn, &QToolButton::clicked, this, [this] {
        const int r = m_queueList->currentRow();
        if (r > 0)
            queueMove(r, r - 1);
    });
    connect(downBtn, &QToolButton::clicked, this, [this] {
        const int r = m_queueList->currentRow();
        if (r >= 0 && r < shownQueue().size() - 1)
            queueMove(r, r + 1);
    });
    connect(remBtn, &QToolButton::clicked, this, [this] {
        const int r = m_queueList->currentRow();
        if (r >= 0 && r != shownQueueIndex())
            queueRemoveAt(r);
    });
    // The same three from the keyboard, while the list has the focus.
    for (const auto &[btn, key] : {std::pair(upBtn, QKeySequence(Qt::ALT | Qt::Key_Up)),
                                   std::pair(downBtn, QKeySequence(Qt::ALT | Qt::Key_Down)),
                                   std::pair(remBtn, QKeySequence(Qt::Key_Delete))}) {
        auto *a = new QAction(m_queueList);
        a->setShortcut(key);
        a->setShortcutContext(Qt::WidgetShortcut);
        connect(a, &QAction::triggered, btn, &QToolButton::click);
        m_queueList->addAction(a);
        btn->setToolTip(QStringLiteral("%1 (%2)").arg(btn->toolTip(), key.toString(QKeySequence::NativeText)));
    }
    foot->addWidget(upBtn);
    foot->addWidget(downBtn);
    foot->addWidget(remBtn);
    foot->addStretch(1);
    m_saveQueueBtn = new QPushButton(tr("Save queue…"));
    connect(m_saveQueueBtn, &QPushButton::clicked, this, [this] {
        // Playback can advance while the name or repeat prompt is open.
        // Capture the displayed rows, including earlier tracks and repeats.
        QJsonArray tracks;
        for (int i = 0; i < m_queueList->count(); ++i)
            tracks.append(m_queueList->item(i)->data(Qt::UserRole + 1).toString());
        if (!tracks.isEmpty()) showPlaylistForm({}, {{"tracks", tracks}});
    });
    foot->addWidget(m_saveQueueBtn);
    v->addLayout(foot);

    m_queueDock->setWidget(panel);
    // Across from the sidebar: the dock areas are not mirrored, the rest is.
    addDockWidget(isRightToLeft() ? Qt::LeftDockWidgetArea : Qt::RightDockWidgetArea, m_queueDock);
    resizeDocks({m_queueDock}, {280}, Qt::Horizontal);
    m_queueDock->hide(); // revealed after login (finishLogin) — see the toggle
    refreshQueuePanel(); // empty-state placeholder
}

// Render the Up-Next list. Locally the rows are m_queue, which tick() replaces
// from one engine snapshot when the version moves. While casting the rows are
// the other device (m_castQueue). A size check against m_queue used to hide
// that device, because the peer is often one track and this window's album is not.
void MainWindow::refreshQueuePanel() {
    if (!m_queueList)
        return;
    const QVector<Track> rows = shownQueue();
    int cur = shownQueueIndex();
    if (cur < 0 || cur >= rows.size())
        cur = -1;

    QSignalBlocker block(m_queueList);
    const int chosen = m_queueList->currentRow(); // where the keyboard was
    m_queueList->clear();
    m_saveQueueBtn->setEnabled(!rows.isEmpty() && !m_currentIsEpisode);
    if (rows.isEmpty()) {
        auto *empty = new QListWidgetItem(tr("Queue is empty"));
        empty->setFlags(Qt::NoItemFlags);
        empty->setData(Qt::UserRole, -1);
        m_queueList->addItem(empty);
        return;
    }
    for (int i = 0; i < rows.size(); ++i) {
        const Track &t = rows[i];
        QString label = displayTitle(t);
        if (!t.artistLine.isEmpty())
            label += QStringLiteral("  ·  ") + t.artistLine;
        auto *it = new QListWidgetItem(label);
        it->setData(Qt::UserRole, i);
        it->setData(Qt::UserRole + 1, t.id);
        if (t.isEpisode || t.id.isEmpty()) m_saveQueueBtn->setEnabled(false);
        it->setToolTip(label);
        QString spoken = spokenTitle(t);
        if (!t.artistLine.isEmpty())
            spoken += QStringLiteral(", ") + t.artistLine;
        if (i == cur) {
            markActive(it, true);
            spoken = tr("Now playing: %1").arg(spoken);
        }
        it->setData(Qt::AccessibleTextRole, spoken);
        m_queueList->addItem(it);
    }
    if (chosen >= 0)
        m_queueList->setCurrentRow(qMin(chosen, m_queueList->count() - 1));
    if (cur >= 0 && cur < m_queueList->count())
        m_queueList->scrollToItem(m_queueList->item(cur));
}

// Clamp m_queueIndex to the current queue bounds and mirror it to the engine.
// Queue edits remap m_queueIndex directly by position rather than scanning for
// m_current.id, so duplicate songs keep the cursor on the playing occurrence.
void MainWindow::syncQueueCursor() {
    if (m_queueIndex >= m_queue.size())
        m_queueIndex = m_queue.size() - 1;
    if (m_loggedIn)
        DZQueueSetIndex(m_queueIndex);
}

// Double-click / "Play now": start the chosen queue row. playCurrent() re-aligns
// the cursor and refreshes the panel.
void MainWindow::castQueueEdit(std::function<void()> edit, bool indexOnly, const QString &okText) {
    if (m_castEditInFlight) {
        statusBar()->showMessage(tr("Couldn't update the queue"), 3000);
        return;
    }
    const QString before = trackIdSeq(m_castQueue);
    const int beforeIndex = m_castQueueIndex;
    const int listener = m_listenerGen;
    m_castEditInFlight = true;
    QtConcurrent::run([this, edit, before, beforeIndex, listener, indexOnly, okText] {
        edit();
        const QByteArray j = takeJson(DZQueueJSON());
        QMetaObject::invokeMethod(this, [this, j, before, beforeIndex, listener, indexOnly, okText] {
            if (listener != m_listenerGen)
                return;
            m_castEditInFlight = false;
            if (!QJsonDocument::fromJson(j).object().value(QStringLiteral("tracks")).isArray()) {
                m_seenQueueVersion = -1; // not read: the rows stay, and tick() asks again
                statusBar()->showMessage(tr("Couldn't update the queue"), 3000);
                return;
            }
            int idx = -1;
            const QVector<Track> rows = parseQueue(j, &idx);
            const bool sameIds = trackIdSeq(rows) == before;
            const bool refused = indexOnly ? (sameIds && idx == beforeIndex) : sameIds;
            m_castQueue = rows;
            m_castQueueIndex = idx;
            m_seenQueueVersion = static_cast<qint64>(DZQueueVersion());
            refreshQueuePanel();
            if (refused)
                statusBar()->showMessage(tr("Couldn't update the queue"), 3000);
            else if (!okText.isEmpty())
                statusBar()->showMessage(okText, 2000);
        }, Qt::QueuedConnection);
    });
}

void MainWindow::queueJumpTo(int row) {
    ++m_mixGen;
    if (castingNow()) {
        if (row < 0 || row >= m_castQueue.size() || row == m_castQueueIndex)
            return;
        castQueueEdit([row] { DZQueueJump(row); }, true, QString());
        return;
    }
    if (row < 0 || row >= m_queue.size())
        return;
    m_queueIndex = row;
    playCurrent();
}

// Remove a queued track (never the one playing). Locally DZQueueRemove(i)
// removes the same index in the engine mirror, and m_queueIndex is remapped by
// position so duplicates never snap the cursor to an earlier copy. While casting
// the index is a row of the other device and the call runs off the UI thread.
void MainWindow::queueRemoveAt(int row) {
    if (castingNow()) {
        if (row < 0 || row >= m_castQueue.size() || row == m_castQueueIndex)
            return;
        castQueueEdit([row] { DZQueueRemove(row); }, false, tr("Removed from queue"));
        return;
    }
    if (row < 0 || row >= m_queue.size() || row == m_queueIndex)
        return;
    // A refill can already be installed while its reply is still in flight.
    // Apply edits to the rows the listener saw and replace the whole Flow queue.
    const bool flow = m_flowPage->ownsQueue();
    if (!flow) DZQueueRemove(row);
    m_queue.removeAt(row);
    if (row < m_queueIndex)
        --m_queueIndex;
    syncQueueCursor();
    if (flow) syncQueueToEngine();
    refreshQueuePanel();
    if (m_queueList)
        m_queueList->setCurrentRow(qBound(0, row, m_queueList->count() - 1));
    statusBar()->showMessage(tr("Removed from queue"), 2000);
}

// Reorder: DZQueueMove(from,to) mirrors QList::move(from,to) on the engine side.
// Remap m_queueIndex through the move by position so duplicate tracks keep the
// cursor on the exact playing occurrence.
void MainWindow::queueMove(int from, int to) {
    if (castingNow()) {
        if (from < 0 || from >= m_castQueue.size() || to < 0 || to >= m_castQueue.size() ||
            from == to)
            return;
        castQueueEdit([from, to] { DZQueueMove(from, to); }, false, QString());
        return;
    }
    if (from < 0 || from >= m_queue.size() || to < 0 || to >= m_queue.size() ||
        from == to)
        return;
    const bool flow = m_flowPage->ownsQueue();
    if (!flow) DZQueueMove(from, to);
    m_queue.move(from, to);
    if (m_queueIndex == from)
        m_queueIndex = to;
    else if (from < m_queueIndex && to >= m_queueIndex)
        --m_queueIndex;
    else if (from > m_queueIndex && to <= m_queueIndex)
        ++m_queueIndex;
    syncQueueCursor();
    if (flow) syncQueueToEngine();
    refreshQueuePanel();
    if (m_queueList)
        m_queueList->setCurrentRow(to);
}

// "Play next": insert immediately after the current track. With nothing on the
// shown queue yet, start the track. While casting the insert goes to the peer
// and does not rewrite the list this window sends.
void MainWindow::queueInsertNext(const Track &t) {
    if (t.id.isEmpty())
        return;
    if (castingNow()) {
        if (m_castQueue.isEmpty() || m_castQueueIndex < 0) {
            playFrom({t}, 0);
            return;
        }
        const QByteArray js = QJsonDocument(trackToJsonObj(t)).toJson(QJsonDocument::Compact);
        castQueueEdit([js] { DZQueueInsertNext(cstr(js)); }, false, tr("Playing next"));
        return;
    }
    if (m_queue.isEmpty() || m_queueIndex < 0) {
        m_queue.append(t);
        syncQueueToEngine();
        refreshQueuePanel();
        statusBar()->showMessage(tr("Added to queue"), 2000);
        return;
    }
    const QByteArray js = QJsonDocument(trackToJsonObj(t)).toJson(QJsonDocument::Compact);
    const bool flow = m_flowPage->ownsQueue();
    if (!flow) DZQueueInsertNext(cstr(js));
    m_queue.insert(m_queueIndex + 1, t);
    // Inserting after m_queueIndex leaves the playing row's position unchanged.
    syncQueueCursor();
    if (flow) syncQueueToEngine();
    refreshQueuePanel();
    statusBar()->showMessage(tr("Playing next"), 2000);
}

// "Add to queue": append to the end. While casting, DZQueueAdd forwards.
// Locally there is no append export, so the whole list is pushed.
void MainWindow::queueAppend(const Track &t) {
    if (t.id.isEmpty())
        return;
    if (castingNow()) {
        if (m_castQueue.isEmpty()) {
            playFrom({t}, 0);
            return;
        }
        const QByteArray id = t.id.toUtf8();
        castQueueEdit([id] { DZQueueAdd(cstr(id), 0); }, false, tr("Added to queue"));
        return;
    }
    m_queue.append(t);
    syncQueueToEngine();
    refreshQueuePanel();
    statusBar()->showMessage(tr("Added to queue"), 2000);
}

// Clear the upcoming tracks. Keep whatever is playing as the sole remaining row
// (cursor 0) so playback stays coherent; empty the queue outright when idle.
// While casting, remove the peer's rows after its cursor. DZQueueSet would
// wipe this window's album instead of the device.
void MainWindow::queueClear() {
    if (castingNow()) {
        const int n = m_castQueue.size();
        const int cur = m_castQueueIndex;
        if (n <= 1 && cur >= 0)
            return;
        // Once the device is gone, the rows would go from the queue of this computer.
        castQueueEdit([n, cur, device = m_castAddr] {
            for (int i = n - 1; i > qMax(cur, -1) && takeJson(DZConnectedDevice()) == device.toUtf8(); --i)
                DZQueueRemove(i);
        }, false, tr("Queue cleared"));
        return;
    }
    if (m_hasCurrent && !m_currentIsEpisode) {
        m_queue = {m_current};
        m_queueIndex = 0;
    } else {
        m_queue.clear();
        m_queueIndex = -1;
    }
    syncQueueToEngine();
    refreshQueuePanel();
    statusBar()->showMessage(tr("Queue cleared"), 2000);
}

// ---- playback -------------------------------------------------------------

// A connected player of the tailnet takes no songs from here: say so, and leave the queue
// as it is.
bool MainWindow::deviceRefusesSongs() {
    if (!DZConnectedOwnMusic())
        return false;
    statusBar()->showMessage(tr("This player chooses its own songs"), 5000);
    return true;
}

void MainWindow::playFrom(const QVector<Track> &list, int index) {
    if (index < 0 || index >= list.size() || deviceRefusesSongs())
        return;
    ++m_mixGen;
    m_queue = list;
    m_queueIndex = index;
    syncQueueToEngine(); // remote controllers see + walk this queue
    playCurrent();
}

void MainWindow::playCurrent() {
    if (m_flowPage->isActivating()) m_flowPage->dismiss();
    if (m_queueIndex < 0 || m_queueIndex >= m_queue.size() || deviceRefusesSongs())
        return;
    const Track t = m_queue[m_queueIndex];
    m_current = t;
    m_hasCurrent = true;
    m_hasPlayed = true;
    m_episodeStarting = false;
    m_currentIsEpisode = false;
    if (m_resumeCard)
        m_resumeCard->setVisible(false);
    setNowPlaying(t);
    m_seek->setRange(0, seekSeconds(t.durationMs));
    m_seek->setValue(0);
    m_posLabel->setText("0:00");
    m_durLabel->setText(timeText(t.durationMs));
    syncQueueIndex(); // keep the engine cursor on the row we're starting
    const QByteArray id = t.id.toUtf8();
    const qint64 dur = t.durationMs;
    // DZPlay prepares the stream over the network — run it off the GUI thread.
    QtConcurrent::run([id, dur, owner = m_listenerKey] {
        if (stillFor(owner))
            DZPlay(cstr(id), dur);
    });
    // Gapless/crossfade: prime the engine with the deterministic next track.
    preloadNext();
    refreshQueuePanel(); // move the "now playing" highlight to this row
}

void MainWindow::setNowPlaying(const Track &t) {
    if (m_explicitBadge)
        m_explicitBadge->setVisible(t.isExplicit);
    if (m_offlineBadge)
        m_offlineBadge->setVisible(m_offlineIds.contains(t.id));
    m_nowPlaying->setText(t.name + "\n" + t.artistLine);
    m_cover->setPixmap(placeholderPix(56));
    refreshLikeButton(); // reflect liked state for the new track

    // Push the new track to the OS media overlay / lock-screen.
    if (m_mpris) {
        m_mpris->updateMetadata(t.name, t.artistLine, t.albumName, t.artworkUrl,
                                t.durationMs, t.id);
        m_mpris->updateStatus(QStringLiteral("Playing"));
        m_lastStatus = QStringLiteral("Playing");
    }
    const int token = ++m_playGen; // a newer track invalidates this cover
    if (!t.artworkUrl.isEmpty())
        fetchImage(t.artworkUrl, [this, token](const QImage &img) {
            if (img.isNull() || token != m_playGen)
                return; // or a later track started before this cover arrived
            m_cover->setPixmap(QPixmap::fromImage(img).scaled(
                56, 56, Qt::KeepAspectRatio, Qt::SmoothTransformation));
        });
}

// DZTogglePause is instant locally but a blocking HTTP request when routed to
// a Connect device — never call it on the GUI thread.
void MainWindow::togglePause() {
    if (DZState() == 4 && m_hasCurrent) {
        if (m_currentIsEpisode) {
            Episode e;
            e.id = m_current.id;
            e.title = m_current.name;
            e.artworkUrl = m_current.artworkUrl;
            e.durationMs = m_current.durationMs;
            playEpisode(e, m_current.artistLine);
        } else {
            playCurrent();
        }
        return;
    }
    QtConcurrent::run([] { DZTogglePause(); });
}

void MainWindow::next() {
    if (DZConnectedOwnMusic()) {
        QtConcurrent::run([] { DZDeviceNext(); });
        return;
    }
    if (m_queue.isEmpty())
        return;
    if (m_shuffle && m_queue.size() > 1) {
        int n = m_queueIndex;
        while (n == m_queueIndex)
            n = QRandomGenerator::global()->bounded(m_queue.size());
        m_queueIndex = n;
    } else if (m_queueIndex + 1 < m_queue.size()) {
        m_queueIndex++;
    } else if (m_repeat == 1) {
        m_queueIndex = 0;
    } else {
        return;
    }
    playCurrent();
}

void MainWindow::prev() {
    if (DZConnectedOwnMusic()) {
        QtConcurrent::run([] { DZDevicePrev(); });
        return;
    }
    if (m_queue.isEmpty())
        return;
    if (m_queueIndex > 0)
        m_queueIndex--;
    playCurrent();
}

// A natural end whose Next did not move. Repeat-all of one row also leaves the
// index put, and the caller skips that. Manual Next does not call this.
void MainWindow::considerAutoplay() {
    if (m_autoplayOffer || m_autoplayBusy)
        return;
    if (castingNow() || m_currentIsEpisode || DZSleepTimerEndOfTrack())
        return;
    if (m_queueIndex < 0 || m_queueIndex >= m_queue.size())
        return;
    if (m_queue[m_queueIndex].isEpisode)
        return;
    const QByteArray offer = takeJson(DZAutoplayOffer());
    const bool engineOffer = !offer.isEmpty();
    if (engineOffer || (DZAutoplay() == 0 && DZAutoplayOffered() == 0)) {
        askAutoplay();
        return;
    }
    if (DZAutoplay() != 0)
        startSimilar(m_queue[m_queueIndex]);
}

void MainWindow::askAutoplay() {
    if (m_autoplayOffer)
        return;
    Track ended;
    if (m_queueIndex >= 0 && m_queueIndex < m_queue.size())
        ended = m_queue[m_queueIndex];
    auto *box = new QMessageBox(this);
    m_autoplayOffer = box;
    box->setIcon(QMessageBox::Question);
    box->setWindowTitle(tr("The queue ended"));
    box->setText(tr("Play similar tracks?"));
    auto *play = box->addButton(tr("Play"), QMessageBox::AcceptRole);
    box->addButton(tr("Not now"), QMessageBox::RejectRole);
    box->setDefaultButton(play);
    box->setAttribute(Qt::WA_DeleteOnClose);
    connect(box, &QDialog::finished, this, [this, play, box, ended](int) {
        m_autoplayOffer = nullptr;
        if (box->clickedButton() == play) {
            // Settings saves with exec, so this box stays open. Ok there
            // clears the offer, and an empty id starts nothing.
            const QByteArray offer = takeJson(DZAutoplayOffer());
            if (!offer.isEmpty())
                DZAnswerAutoplay(1);
            else {
                DZSetAutoplay(1);
                startSimilar(ended);
            }
        } else {
            DZAnswerAutoplay(0);
        }
    });
    box->open();
}

void MainWindow::startSimilar(const Track &seed) {
    if (m_autoplayBusy || seed.id.isEmpty() || seed.isEpisode || !m_loggedIn)
        return;
    m_autoplayBusy = true;
    const QString seedId = seed.id;
    const QByteArray idb = seedId.toUtf8();
    const int listener = m_listenerGen;
    QtConcurrent::run([this, idb, seedId, listener] {
        const QByteArray j = takeJson(DZTrackMixJSON(cstr(idb)));
        QMetaObject::invokeMethod(this, [this, j, seedId, listener] {
            if (listener != m_listenerGen)
                return;
            m_autoplayBusy = false;
            if (m_queueIndex < 0 || m_queueIndex >= m_queue.size() ||
                m_queue[m_queueIndex].id != seedId)
                return;
            if (jsonFailed(j)) {
                statusBar()->showMessage(tr("Couldn't find similar tracks"), 4000);
                return;
            }
            const int at = m_queue.size();
            for (const Track &t : parseTracks(j)) {
                if (t.id.isEmpty() || t.isEpisode)
                    continue;
                bool known = false;
                for (const Track &have : m_queue) {
                    if (have.id == t.id) { known = true; break; }
                }
                if (!known)
                    m_queue.append(t);
            }
            if (m_queue.size() == at) {
                statusBar()->showMessage(tr("Couldn't find similar tracks"), 4000);
                return;
            }
            m_queueIndex = at;
            syncQueueToEngine();
            playCurrent();
        }, Qt::QueuedConnection);
    });
}

// The next index that will play if nothing intervenes — linear next, or wrap to
// 0 under repeat-all. Returns -1 when there is no deterministic next (shuffle,
// repeat-one, or end of a non-repeating queue), in which case nothing is
// preloaded and the engine won't gaplessly swap.
int MainWindow::nextIndexDeterministic() const {
    if (m_shuffle || m_repeat == 2 || m_queue.isEmpty())
        return -1;
    if (m_queueIndex + 1 < m_queue.size())
        return m_queueIndex + 1;
    if (m_repeat == 1)
        return 0; // repeat-all wraps deterministically
    return -1;
}

// Preload the deterministic next track so the engine can swap to it gaplessly /
// with a crossfade when the current one ends. No-op unless that's enabled.
void MainWindow::preloadNext() {
    if (!autoTransitionEnabled())
        return;
    const int ni = nextIndexDeterministic();
    if (ni < 0 || ni >= m_queue.size())
        return;
    const Track t = m_queue[ni];
    if (t.id.isEmpty())
        return;
    const QByteArray id = t.id.toUtf8();
    const qint64 dur = t.durationMs;
    QtConcurrent::run([id, dur] { DZPreload(cstr(id), dur); });
}

// DZSetVolume is instant locally but a blocking HTTP request (15 s timeout)
// when routed to a Connect device, and valueChanged fires for every step of a
// slider drag — send from a single worker that always pushes the newest value,
// coalescing the intermediate ones.
void MainWindow::setVolume(int percent) {
    if (m_mpris)
        m_mpris->updateVolume(percent / 100.0);
    m_pendingVol.store(percent);
    if (m_volInFlight.exchange(true))
        return; // the live sender picks the new value up
    QtConcurrent::run([this] {
        int sent = -1;
        for (;;) {
            const int v = m_pendingVol.load();
            if (v != sent) {
                DZSetVolume(v / 100.0);
                sent = v;
                continue;
            }
            m_volInFlight.store(false);
            // A setVolume() racing between the load and the store above saw
            // the sender as still alive and didn't start one — reclaim it.
            if (m_pendingVol.load() == sent || m_volInFlight.exchange(true))
                return;
        }
    });
}

// ---- OpenDeezer Connect (LAN device picker) -------------------------------

// Cast button: discover OpenDeezer instances on the LAN, then offer a Spotify-
// Connect-style picker. Discovery blocks ~0.7s on the network, so it runs on a
// worker and the modal picker opens with the results (mirroring addTrackToPlaylist).
void MainWindow::openConnectPicker() {
    if (!m_loggedIn)
        return;
    // Re-entrancy guard: ignore extra clicks while a scan is already in flight so
    // a burst of clicks can't stack worker scans (and, in turn, stacked dialogs).
    if (m_connectScan)
        return;
    const int scan = m_connectScan = DZNewDeviceScan();
    // Loading state: disable the button and announce the scan. Discovery ALWAYS
    // re-runs here, so every open reflects the current LAN — never a stale list.
    if (m_connectBtn)
        m_connectBtn->setEnabled(false);
    statusBar()->showMessage(tr("Scanning for devices…"));
    QtConcurrent::run([this, scan] {
        const QVector<ConnectDevice> devs = parseDevices(takeJson(DZRunDeviceScan(scan, 700)));
        // After the scan: it tells whether its search went well.
        const QJsonObject tailnet = QJsonDocument::fromJson(takeJson(DZTailnetStatusJSON())).object();
        QString connected;
        if (char *c = DZConnectedDevice()) {
            connected = QString::fromUtf8(c);
            DZFree(c);
        }
        QMetaObject::invokeMethod(this, [this, scan, devs, connected, tailnet] {
            if (scan != m_connectScan)
                return;
            statusBar()->clearMessage();
            if (m_connectBtn)
                m_connectBtn->setEnabled(true);
            m_connectScan = 0;
            // A brand-new dialog + QListWidget is built from these fresh results
            // every time, so no stale device state can survive between opens.
            showConnectPicker(devs, connected, tailnet);
        }, Qt::QueuedConnection);
    });
}

void MainWindow::showConnectPicker(const QVector<ConnectDevice> &devices,
                                   const QString &connectedAddr, const QJsonObject &tailnet) {
    const bool overTailnet = tailnet.value("config").toObject().value("provider").toString() ==
                             QLatin1String("system");
    QDialog dlg(this);
    dlg.setWindowTitle(QStringLiteral("OpenDeezer Connect"));
    auto *v = new QVBoxLayout(&dlg);
    v->addWidget(new QLabel(tr("Play on a device:")));
    auto *list = new QListWidget;

    list->setAccessibleName(tr("Play on a device:"));
    auto markCurrent = [](QListWidgetItem *it) {
        markActive(it, true);
        it->setData(Qt::AccessibleTextRole, it->text() + QStringLiteral(", ") + tr("Current"));
    };

    // "This computer" — selecting it returns playback here (DZDisconnectDevice).
    auto *here = new QListWidgetItem(tr("This computer") + QStringLiteral("\n") + tr("Local playback"));
    here->setData(Qt::UserRole, QString());  // empty addr = local
    list->addItem(here);
    QListWidgetItem *active = here;          // current connection (default: local)
    if (connectedAddr.isEmpty())
        markCurrent(here);

    for (const ConnectDevice &d : devices) {
        QString sub = overTailnet ? (!d.reachable ? tr("Not reachable")
                                     : d.paired   ? tr("Paired")
                                                  : tr("Asks for a pairing code"))
                                  : deviceTypeLabel(d.client);
        if (!d.version.isEmpty())
            sub += QStringLiteral(" · OpenDeezer ") + d.version;
        auto *it = new QListWidgetItem(
            (d.name.isEmpty() ? QStringLiteral("OpenDeezer") : d.name) + "\n" + sub);
        it->setData(Qt::UserRole, d.addr);
        it->setData(Qt::UserRole + 1, d.name);
        if (!d.reachable)
            it->setFlags(Qt::NoItemFlags);
        list->addItem(it);
        if (!d.addr.isEmpty() && d.addr == connectedAddr) {
            markCurrent(it);
            active = it;
        }
    }
    if (devices.isEmpty() && !overTailnet) {
        auto *none = new QListWidgetItem(tr("No devices found."));
        none->setFlags(Qt::NoItemFlags); // a hint, not a selectable row
        list->addItem(none);
    }

    list->setCurrentItem(active);
    v->addWidget(list, 1);
    connect(this, &MainWindow::listenerChanging, &dlg, &QDialog::reject);
    auto note = [v](const QString &text) {
        auto *l = new QLabel(text);
        l->setWordWrap(true);
        v->addWidget(l);
    };
    if (overTailnet && !tailnet.value("searchError").toString().isEmpty())
        note(tr("Your Tailscale devices could not be searched."));
    if (overTailnet)
        note(devices.isEmpty() ? tr("No players yet. Add one in Settings, under Remote control.")
                               : tr("Over Tailscale you control what a player is playing. "
                                    "Its settings decide whether you may also choose the songs."));
    auto *bb = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    v->addWidget(bb);
    connect(bb, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(bb, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    connect(list, &QListWidget::itemActivated, &dlg, &QDialog::accept);
    if (dlg.exec() != QDialog::Accepted)
        return;
    QListWidgetItem *sel = list->currentItem();
    if (!sel || !(sel->flags() & Qt::ItemIsSelectable))
        return;
    const QString addr = sel->data(Qt::UserRole).toString();
    if (addr.isEmpty())
        disconnectDevice();
    else
        connectDevice(addr, sel->data(Qt::UserRole + 1).toString());
}

// Route playback to the chosen device. DZConnectDevice does a network handshake,
// so it runs on a worker; the button + status bar reflect the result.
void MainWindow::connectDevice(const QString &addr, const QString &name) {
    const QByteArray ab = addr.toUtf8();
    const QString label = name.isEmpty() ? addr : name;
    m_connectName = label;
    statusBar()->showMessage(tr("Connecting to %1…").arg(label));
    const int listener = m_listenerGen;
    QtConcurrent::run([this, ab, label, addr, name, listener, owner = m_listenerKey] {
        const int ok = stillFor(owner) && DZConnectDevice(cstr(ab));
        const int needsPair = ok ? 0 : DZConnectNeedsPairing();
        QMetaObject::invokeMethod(this, [this, ok, needsPair, label, addr, name, listener] {
            if (listener != m_listenerGen)
                return;
            if (!ok)
                m_connectName.clear();
            if (ok)
                statusBar()->showMessage(tr("Playing on %1").arg(label), 4000);
            else if (!needsPair)
                statusBar()->showMessage(tr("Couldn't connect to %1").arg(label), 4000);
            refreshConnectButton();
            // That device only accepts paired controllers: ask for its code. Last,
            // because the prompt is modal.
            if (!ok && needsPair)
                promptPairing(addr, name, false);
        }, Qt::QueuedConnection);
    });
}

// Pairing prompt for a device that refused the connect. The code is the one the
// device's phone remote shows: single use, valid 5 minutes. DZPairDevice is a
// network call, so it runs on a worker; once paired, the normal connectDevice()
// runs again for the same address. A refused code re-opens the prompt saying so
// (the engine does not report why), until the user cancels.
void MainWindow::promptPairing(const QString &addr, const QString &name, bool refused) {
    const QString label = name.isEmpty() ? addr : name;
    statusBar()->showMessage(tr("%1 requires pairing").arg(label), 6000);
    QInputDialog dlg(this);
    dlg.setWindowTitle(tr("Pairing required"));
    dlg.setInputMode(QInputDialog::TextInput);
    const bool tailnet = addr.startsWith(QLatin1String("https://"));
    dlg.setLabelText(
        tailnet ? (refused ? tr("That code was not accepted. Open pairing on the player again "
                                "and type the new code.")
                           : tr("Open pairing on the player and type its 6-digit code:"))
        : refused ? tr("That code was not accepted. Check that the phone remote is "
                     "on there and type the code it shows now.")
                : tr("This device requires pairing. Turn on the phone remote there "
                     "and type its 6-digit code:"));
    // The message is whole sentences: wrap it rather than stretch the dialog.
    if (auto *msg = dlg.findChild<QLabel *>())
        msg->setWordWrap(true);
    connect(this, &MainWindow::listenerChanging, &dlg, &QDialog::reject);
    if (dlg.exec() != QDialog::Accepted)
        return;
    const QString code = dlg.textValue().trimmed();
    if (code.isEmpty())
        return;
    const QByteArray ab = addr.toUtf8();
    const QByteArray cb = code.toUtf8();
    statusBar()->showMessage(tr("Connecting to %1…").arg(label));
    const int listener = m_listenerGen;
    QtConcurrent::run([this, ab, cb, addr, name, listener] {
        const int paired = DZPairDevice(cstr(ab), cstr(cb));
        QMetaObject::invokeMethod(this, [this, paired, addr, name, listener] {
            if (listener != m_listenerGen)
                return;
            if (paired)
                connectDevice(addr, name);
            else
                promptPairing(addr, name, true);
        }, Qt::QueuedConnection);
    });
}

// Return playback to this computer. DZDisconnectDevice sends a synchronous
// Stop to the remote peer, so it runs on a worker like connectDevice.
void MainWindow::disconnectDevice() {
    statusBar()->showMessage(tr("Disconnecting…"));
    const int listener = m_listenerGen;
    QtConcurrent::run([this, listener] {
        DZDisconnectDevice();
        QMetaObject::invokeMethod(this, [this, listener] {
            if (listener != m_listenerGen)
                return;
            m_connectName.clear();
            statusBar()->showMessage(tr("Playing on this computer"), 3000);
            refreshConnectButton();
        }, Qt::QueuedConnection);
    });
}

// Paint the repeat toggle for the given mode (0 off, 1 all, 2 one) and record it
// in m_repeat. Emits nothing to the engine — the click handler commands DZSetRepeat
// and tick() calls this to reconcile the button with engine truth (phone remote /
// control API / routed device). Uses QToolButton::clicked (not toggled), so
// setChecked here never re-fires the cycle handler.
void MainWindow::applyRepeatButton(int mode) {
    m_repeat = mode;
    if (!m_repeatBtn)
        return;
    m_repeatBtn->setIcon(QIcon::fromTheme(
        mode == 2 ? QStringLiteral("media-playlist-repeat-song")
                  : QStringLiteral("media-playlist-repeat")));
    m_repeatBtn->setChecked(mode != 0);
    const QString label = mode == 0 ? tr("Repeat: off")
                        : mode == 1 ? tr("Repeat: all")
                                    : tr("Repeat: one");
    m_repeatBtn->setToolTip(label);
    m_repeatBtn->setAccessibleName(label);
}

// Set the shuffle toggle without re-commanding the engine. m_shuffleBtn drives
// DZSetShuffle from its toggled() signal, so tick()'s reconcile blocks signals
// while syncing the button to engine truth to avoid a feedback command.
void MainWindow::applyShuffleButton(bool on) {
    m_shuffle = on;
    if (!m_shuffleBtn)
        return;
    QSignalBlocker block(m_shuffleBtn);
    m_shuffleBtn->setChecked(on);
}

// Paint the cast button: accent + the device name in the tooltip when routed to
// a remote device, plain otherwise. The connected address is authoritative.
void MainWindow::refreshConnectButton() {
    if (!m_connectBtn)
        return;
    QString connected;
    if (char *c = DZConnectedDevice()) {
        connected = QString::fromUtf8(c);
        DZFree(c);
    }
    if (connected != m_castAddr) {
        m_castAddr = connected; // the truth tick() diffs against
        m_seenQueueVersion = -1; // the next read is the other side's queue, whatever its number
    }
    const bool remote = !connected.isEmpty();
    const QString label = remote
        ? tr("Connected to %1 — choose a device")
              .arg(m_connectName.isEmpty() ? connected : m_connectName)
        : tr("Connect to a device");
    m_connectBtn->setChecked(remote);
    m_connectBtn->setToolTip(label);
    m_connectBtn->setAccessibleName(label);

    // Persistent "Playing on <device>" indicator in the status-bar corner while
    // routed to a Connect device; hidden when playing locally. Built lazily on
    // first cast (mirrors the Free-quality hint).
    if (remote) {
        const QString name = m_connectName.isEmpty() ? connected : m_connectName;
        if (!m_castLabel) {
            m_castLabel = new QLabel;
            QFont cf = m_castLabel->font();
            cf.setBold(true);
            m_castLabel->setFont(cf);
            m_castLabel->setForegroundRole(QPalette::Link);
            statusBar()->addPermanentWidget(m_castLabel);
        }
        m_castLabel->setText(tr("Playing on %1").arg(name));
        m_castLabel->show();
    } else if (m_castLabel) {
        m_castLabel->hide();
    }
}

// ---- the speed of podcast episodes ----------------------------------------

bool MainWindow::episodeHere() const { return m_currentIsEpisode && !castingNow(); }

static QString speedText(double speed) { return QLocale().toString(speed, 'g', 3) + QStringLiteral("×"); }

QMenu *MainWindow::speedMenu() {
    if (m_speedMenu)
        return m_speedMenu;
    m_speedMenu = new QMenu(tr("Playback speed"), this);
    m_speedMenu->setEnabled(false);
    auto *group = new QActionGroup(m_speedMenu);
    for (const double speed : {0.5, 0.75, 1.0, 1.25, 1.5, 1.75, 2.0}) {
        QAction *a = group->addAction(m_speedMenu->addAction(speedText(speed)));
        a->setCheckable(true);
        a->setData(speed);
        connect(a, &QAction::triggered, this, [this, speed] {
            DZSetEpisodeSpeed(speed);
            syncSpeed(episodeHere());
        });
    }
    return m_speedMenu;
}

void MainWindow::syncSpeed(bool episode) {
    const double speed = DZEpisodeSpeed();
    const QString text = speedText(speed);
    if (m_speedMenu->isEnabled() != episode)
        m_speedMenu->setEnabled(episode);
    m_speedBtn->setVisible(episode);
    m_likeBtn->setVisible(!episode);
    if (m_speedBtn->text() != text) {
        m_speedBtn->setText(text);
        m_speedBtn->setAccessibleName(tr("Playback speed") + QStringLiteral(": ") + text);
        for (QAction *a : m_speedMenu->actions())
            a->setChecked(a->data().toDouble() == speed);
    }
    if (m_mpris)
        m_mpris->updateRate(episode ? speed : 1.0);
}

// ---- poll loop ------------------------------------------------------------

void MainWindow::tick() {
    // Without a login only the No-Internet page's cached songs can be playing.
    if (!m_loggedIn && !m_offlineActive)
        return;
    // Eviction and a finished download move DZCacheVersion. DZCacheJSON reads
    // the disk, so only reload the badges when the counter does.
    if (static_cast<qint64>(DZCacheVersion()) != m_cacheVersion) {
        if (reloadOfflineIds() && !m_loggedIn)
            refreshOfflineList();
    }
    const int   st  = DZState();
    const qint64 pos = DZPositionMS();
    const qint64 dur = DZDurationMS();
    const bool episode = episodeHere();
    syncSpeed(episode);
    if (m_prevBtn->property("episode").toBool() != episode) {
        m_prevBtn->setProperty("episode", episode);
        m_prevBtn->setToolTip(episode ? tr("Back 15 seconds") : tr("Previous"));
        m_nextBtn->setToolTip(episode ? tr("Forward 30 seconds") : tr("Next"));
        m_prevBtn->setAccessibleName(m_prevBtn->toolTip());
        m_nextBtn->setAccessibleName(m_nextBtn->toolTip());
        m_prevBtn->setIcon(style()->standardIcon(
            episode ? QStyle::SP_MediaSeekBackward : QStyle::SP_MediaSkipBackward));
        m_nextBtn->setIcon(style()->standardIcon(
            episode ? QStyle::SP_MediaSeekForward : QStyle::SP_MediaSkipForward));
    }

    if (dur > 0 && m_seek->maximum() != seekSeconds(dur))
        m_seek->setRange(0, seekSeconds(dur));
    if (!m_seeking)
        m_seek->setValue(static_cast<int>(pos / 1000));
    m_posLabel->setText(timeText(pos));
    if (dur > 0)
        m_durLabel->setText(timeText(dur));

    const QString playLabel = st == 2 ? tr("Pause") : st == 4 && m_hasCurrent ? tr("Retry") : tr("Play");
    if (m_playBtn->accessibleName() != playLabel) { // not on every tick: it is spoken
        m_playBtn->setIcon(style()->standardIcon(
            st == 2 ? QStyle::SP_MediaPause : QStyle::SP_MediaPlay));
        m_playBtn->setAccessibleName(playLabel);
        m_playBtn->setToolTip(playLabel);
    }

    // Reconcile the repeat/shuffle toggles with the engine's truth so external
    // changes (phone remote, control API, a routed Connect device) reflect. The
    // click/toggle handlers command the engine; this reads it back. DZGetRepeat
    // returns "off"/"all"/"one" (malloc'd — free with DZFree).
    if (char *rp = DZGetRepeat()) {
        const QByteArray mode(rp);
        DZFree(rp);
        const int rm = mode == "one" ? 2 : mode == "all" ? 1 : 0;
        if (rm != m_repeat)
            applyRepeatButton(rm);
    }
    const bool sh = (DZGetShuffle() != 0);
    if (sh != m_shuffle)
        applyShuffleButton(sh);

    // Mirror an externally-changed volume (phone remote / control API / routed
    // device) back into the slider while no local send is pending, so the slider
    // tracks reality and the next local nudge can't snap audio to a stale value.
    // Guard against a slider drag in progress. Block signals so setValue doesn't
    // bounce back through setVolume as a redundant command. (Mirrors macOS.)
    if (!m_volInFlight.load() && !m_vol->isSliderDown()) {
        const int v = static_cast<int>(qRound(DZVolume() * 100));
        if (v != m_vol->value()) {
            QSignalBlocker block(m_vol);
            m_vol->setValue(v);
        }
    }

    // Keep the casting indicator honest against the engine's connected-device
    // truth (covers a remote-initiated disconnect). DZConnectedDevice is a cheap
    // cached read; only repaint when it actually changes.
    {
        QString conn;
        if (char *c = DZConnectedDevice()) {
            conn = QString::fromUtf8(c);
            DZFree(c);
        }
        if (conn != m_castAddr)
            refreshConnectButton();
    }

    // Mirror playback status + position to the OS media controls. DZState enum:
    // 0 Stopped, 1 Loading, 2 Playing, 3 Paused, 4 Errored.
    if (m_mpris) {
        const QString status = st == 2 ? QStringLiteral("Playing")
                               : st == 3 ? QStringLiteral("Paused")
                                         : QStringLiteral("Stopped");
        if (status != m_lastStatus) {
            m_mpris->updateStatus(status);
            m_lastStatus = status;
        }
        m_mpris->updatePosition(pos);
    }

    // Keep the now-playing display in sync with the engine's truth: tracks started
    // on this device AND, when routed via OpenDeezer Connect, the remote device's
    // current track. Act only on a real track whose id differs from what's shown;
    // an empty object ("{}", no id) leaves the display untouched (keep last). The
    // id guard means setNowPlaying — and so the artwork refetch — runs only on an
    // actual change, avoiding flicker and redundant cover downloads.
    const QByteArray npJson = takeJson(DZNowPlayingJSON());
    if (!npJson.isEmpty()) {
        const Track nt = parseTrack(QJsonDocument::fromJson(npJson).object());
        if (!m_episodeStarting && !nt.id.isEmpty() && nt.id != m_current.id) {
            m_current = nt;
            m_hasCurrent = true;
            m_episodeStarting = false;
            m_currentIsEpisode = false;
            setNowPlaying(nt);
        }
    }
    if (!m_loggedIn)
        refreshOfflineControls(st); // No-Internet page: button + playing row

    // Follow the engine queue cursor. Once the GUI mirrors its queue to the
    // engine (DZQueueSet + DZQueueSetIndex), the ENGINE owns natural-finish
    // auto-advance and DZFinishedCount stops bumping for those finishes — so the
    // counter-driven block at the bottom won't fire for them. Adopt an
    // engine-driven advance into the GUI's queue pointer (now-playing was
    // already refreshed above from DZNowPlayingJSON) and re-arm the
    // deterministic preload so gapless/crossfade keeps working for later tracks.
    // qi == -1 means no synced queue (e.g. a podcast episode) — leave the
    // DZFinishedCount path in charge there. A user-initiated next/prev keeps the
    // cursor aligned via syncQueueIndex(), so qi == m_queueIndex and this no-ops.
    // A content change replaces the rows and the cursor from one snapshot, even
    // when the cursor itself did not move. While casting that snapshot is the
    // peer and must not become m_queue. Our own DZQueueSet sets the seen version
    // before it returns, so this does not adopt the list we just wrote.
    // A version we could not read belongs to a list we do not have, so its
    // index must not move this window's rows.
    bool queueUnread = false;
    if (!m_queuePushInFlight && !m_castEditInFlight) {
        const qint64 ver = static_cast<qint64>(DZQueueVersion());
        if (!castingNow() && (m_flowPage->isActivating() || m_flowPage->isRefilling()) && ver != m_seenQueueVersion) {
            // Flow must compare its reply with the rows from before the append.
            queueUnread = true;
        } else if (ver != m_seenQueueVersion) {
            const QByteArray raw = takeJson(DZQueueJSON());
            const QJsonDocument doc = QJsonDocument::fromJson(raw);
            // An object without a tracks array is not an empty queue. A bare
            // array is not the snapshot shape. Leave the list and the version.
            if (doc.isObject() && doc.object().value(QStringLiteral("tracks")).isArray()) {
                int idx = -1;
                const QVector<Track> rows = parseQueue(raw, &idx);
                if (castingNow()) {
                    m_castQueue = rows;
                    m_castQueueIndex = idx;
                } else {
                    m_queue = rows;
                    if (rows.isEmpty())
                        m_queueIndex = -1;
                    else if (idx >= 0 && idx < rows.size())
                        m_queueIndex = idx;
                    else
                        m_queueIndex = 0;
                    preloadNext();
                }
                m_seenQueueVersion = ver;
                refreshQueuePanel();
            } else {
                queueUnread = true;
            }
        }
    }
    // Cursor-only follow. DZQueueIndex while casting is the peer's row, so it
    // must not move the list this window sends.
    const int qi = DZQueueIndex();
    if (!queueUnread && !castingNow() && qi >= 0 && qi < m_queue.size() && qi != m_queueIndex) {
        m_queueIndex = qi;
        preloadNext();
        refreshQueuePanel(); // follow the engine-driven advance in the Up-Next panel
    }

    // Show the actual output format next to the now-playing title.
    if (m_hasCurrent) {
        QString sub = st == 4 ? tr("Couldn't play this track") : m_current.artistLine;
        if (st != 4) {
            if (char *fp = DZFormat()) {
                if (*fp)
                    sub += QStringLiteral("   ·   ") + QString::fromUtf8(fp);
                DZFree(fp);
            }
        }
        if (m_explicitBadge)
            m_explicitBadge->setVisible(m_current.isExplicit);
        m_nowPlaying->setText(m_current.name + "\n" + sub);
    }

    // Flag when the engine is only streaming a 30-second preview (e.g. a track
    // not fully available on the current plan / region). Hidden when idle.
    if (m_previewBadge)
        m_previewBadge->setVisible(m_hasCurrent && DZIsPreview() == 1);

    // Reconcile the "offline" badge with the current track (covers a track that
    // was saved for offline while it kept playing).
    if (m_offlineBadge)
        m_offlineBadge->setVisible(m_hasCurrent && !m_currentIsEpisode &&
                                   m_offlineIds.contains(m_current.id));

    m_syncPlayback(st == 2);

    // Lyrics page: follow the playing track and keep the synced line highlighted.
    if (m_stack->currentIndex() == 4) {
        if (m_lyricsFollowsPlayback && m_hasCurrent &&
            m_current.id != m_lyricsRequestedId)
            loadLyrics(m_current.id,
                       m_current.name + QStringLiteral("   ·   ") + m_current.artistLine);
        updateLyricsHighlight(pos);
    }

    // A newly selected title may still be resolving. Its predecessor
    // publishes a final marker only when the engine actually replaces it.
    if (m_stack->currentIndex() == 8) {
        const QString active = activeEpisode(m_current.id) ? m_current.id : QString();
        if (active != m_activeEpisodeId) {
            m_activeEpisodeId = active;
            updatePodcastActions();
        }
        // Keep a change pending during an archive, feed or write. Only a
        // subsequent local read consumes it, never a repeated mutation.
        if (m_progressVersion != DZPodcastProgressVersion() && !m_shelfLoading &&
            !m_episodeLoading && !m_profileSwitching && !m_episodes.isEmpty() && !m_podcastShelf.isEmpty())
            requestPodcastShelf({}, true);
    }
    const int f = DZFinishedCount();
    if (f != m_lastFinished) {
        m_lastFinished = f;
        const int ni = nextIndexDeterministic();
        if (m_repeat == 2) {
            playCurrent(); // repeat-one
        } else if (autoTransitionEnabled() && ni >= 0 && DZState() == 2 /* Playing */) {
            // The engine already swapped to the preloaded next track gaplessly /
            // with a crossfade, so it is still playing. Advance the UI's queue
            // pointer WITHOUT a fresh DZPlay, refresh the now-playing surfaces,
            // and prime the track after this one.
            m_queueIndex = ni;
            m_current = m_queue[m_queueIndex];
            m_hasCurrent = true;
            m_episodeStarting = false;
            m_currentIsEpisode = false;
            setNowPlaying(m_current);
            m_seek->setRange(0, seekSeconds(m_current.durationMs));
            m_durLabel->setText(timeText(m_current.durationMs));
            preloadNext();
            refreshQueuePanel(); // advance the Up-Next highlight
        } else {
            const int before = m_queueIndex;
            const int nbefore = m_queue.size();
            next(); // no preload (or engine stopped) — start the next normally
            // Repeat-all of a single row leaves the index put and already replayed.
            if (m_queueIndex == before && m_queue.size() == nbefore && m_repeat != 1)
                considerAutoplay();
        }
    }
    m_flowPage->tick(st);
    const int miss = DZAutoplayMissCount();
    if (miss != m_lastAutoplayMiss) {
        m_lastAutoplayMiss = miss;
        if (miss > 0)
            statusBar()->showMessage(tr("Couldn't find similar tracks"), 4000);
    }
}
