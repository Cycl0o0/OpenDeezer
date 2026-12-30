// OpenDeezer — native KDE / Qt6 Widgets front-end.
//
// The whole engine (login, browse, Blowfish decrypt, MP3 decode, ALSA playback)
// is the Go core compiled to a C static archive (lib/libdeezercore.a) and linked
// in-process. This file is UI only: a QMainWindow with a QListWidget sidebar, a
// QStackedWidget of content pages (track table / playlist grid / search), and a
// bottom transport bar. Every blocking DZ* call is marshalled onto a worker via
// QtConcurrent::run and the result is pushed back to the GUI thread with
// QMetaObject::invokeMethod.
#pragma once

#include <QMainWindow>
#include <QTabBar>
#include <QVector>
#include <QThreadPool>
#include <QElapsedTimer>
#include <QHash>
#include <QJsonArray>
#include <QJsonObject>
#include <QPersistentModelIndex>
#include <QPointer>
#include <QSet>
#include <QString>
#include <atomic>
#include <functional>

QT_BEGIN_NAMESPACE
class QAction;
class QDialog;
class QMenu;
class QMessageBox;
class QListWidget;
class QListWidgetItem;
class QStackedWidget;
class QTableWidget;
class QAbstractItemView;
class QLabel;
class QSlider;
class QToolButton;
class QLineEdit;
class QTimer;
class QImage;
class QByteArray;
class QCloseEvent;
class QSystemTrayIcon;
class QFrame;
class QVBoxLayout;
class QHBoxLayout;
class QPushButton;
class QDockWidget;
class QSplitter;
class QTabWidget;
QT_END_NAMESPACE

class AlbumLine;
class MprisController;
class HistoryPeriod;

// Wire models — mirror the JSON emitted by corelib (jTrack/jAlbum/jPlaylist).
struct Track {
    QString id, name, artistLine, albumName, artworkUrl;
    QString artistId;            // jTrack.artists[0].id — drives the artist view
    qint64  durationMs = 0;
    bool    isExplicit = false;  // jTrack.explicit — shows the "E" badge
    bool    isEpisode  = false;  // history rows only: replay via the episode path
};
struct Album {
    QString id, name, artistLine, artworkUrl;
    QString year;                // only among the releases of an artist
};
struct Playlist {
    QString id, name, owner, artworkUrl, ownerId;
    int     trackCount = 0;
    bool    collaborative = false; // jPlaylist.collaborative — others may contribute
    bool    canEdit = false;       // jPlaylist.canEdit — this profile may add/remove tracks
};
// jArtistInfo: {id,name,artworkUrl,nbFans}.
struct ArtistInfo {
    QString id, name, artworkUrl;
    int     nbFans = 0;
};
// jPodcast: {id,name,description,artworkUrl,episodeCount}.
struct Podcast {
    QString id, name, description, artworkUrl;
    int     episodeCount = 0;
};
// jEpisode: {id,title,description,artworkUrl,durationMs,releaseDate}.
struct Episode {
    QString id, title, description, artworkUrl, releaseDate, podcastName;
    qint64  durationMs = 0;
};
// One timed line of synced lyrics ({timeMs,text}).
struct LyricsLine {
    qint64  timeMs = 0;
    QString text;
};
// DZLyricsJSON result: {plain, synced:[{timeMs,text}], isSynced}.
struct LyricsData {
    bool                isSynced = false;
    QString             plain;
    QVector<LyricsLine> lines;   // populated only when isSynced
};
// One OpenDeezer Connect device from DZDiscoverDevices ({name,addr,client,version}).
// addr is the control-API host:port; client maps to a friendly device type.
struct ConnectDevice {
    QString name, addr, client, version;
    bool    reachable = true, paired = false; // told only for players of the tailnet
};
// One Deezer Family profile from DZProfilesJSON
// ({userId,name,pictureUrl,isKid,isAdmin,current}).
struct FamilyProfile {
    QString userId, name, pictureUrl;
    bool    isKid   = false;
    bool    isAdmin = false;
    bool    current = false;
};

class MainWindow : public QMainWindow {
    friend class FlowPage;
    friend class OfflineShelf;
    void openOfflineShelf(bool prepare = false);
    void closeOfflineShelf();
    QByteArray m_coldOwner;
    QPushButton *m_offlineRetryLists = nullptr;
    QToolButton *m_saveList = nullptr;
    bool m_savingLikes = false;
    QString m_listCover;
    class FlowPage *m_flowPage = nullptr;
    static QVector<Track> flowRows(const QByteArray &json);
    Q_OBJECT
public:
    explicit MainWindow(QWidget *parent = nullptr);
    ~MainWindow() override;

signals:
    void listenerChanging();
    void playlistViewExpired();

protected:
    void closeEvent(QCloseEvent *event) override;
    void changeEvent(QEvent *event) override;
    bool eventFilter(QObject *watched, QEvent *event) override; // playbackmenu.cpp

private:
    // ---- UI construction ----
    void          buildMenu();
    void          buildPlaybackMenu();         // playbackmenu.cpp
    static void   addMnemonics(QMenu *menu);   // playbackmenu.cpp
    void          buildSidebar();
    QWidget      *buildHomePage();
    QWidget      *buildTracksPage();
    QWidget      *buildPlaylistsPage();
    QWidget      *buildSearchPage();
    QWidget      *buildLyricsPage();
    QWidget      *buildArtistPage();
    QWidget      *buildChartsPage();
    QWidget      *buildExplorePage();
    QWidget      *buildPodcastsPage();
    QWidget      *buildPodcastEpisodesPage();
    QWidget      *buildHistoryPage();          // recently played + listening stats
    QWidget      *buildTransport();
    QTableWidget *makeTrackTable(const QString &name); // name: for screen readers
    // Right-click track menu: "Go to Artist" / "Show Lyrics" / "Add to" or "Remove
    // from Liked Songs" / "Add to Playlist…" (and "Remove from this playlist" when the
    // shared table is showing a playlist the profile may edit); src points at the
    // QVector backing that table's rows.
    void          installTrackMenu(QTableWidget *table, QVector<Track> *src);
    // Right-click menu of the lists of covers: "Add album to playlist…" and "Copy link",
    // for the card a tag names.
    static constexpr int kCard = Qt::UserRole + 8;
    static void   tagCard(QListWidgetItem *it, const QString &kind, const QString &id,
                          const QString &name, const QString &ownerId = {});
    void          installCardMenu(QListWidget *list);
    void          showCardMenu(QListWidget *list, const QPoint &pos);
    // The public page, or empty when this kind or id cannot be shared.
    QString       sharePage(const QString &kind, const QString &id);
    void          copyPage(const QString &kind, const QString &id);
    // Null when sharePage is empty, so a row with no link gains no action.
    QAction      *addCopyAction(QMenu *menu, const QString &kind, const QString &id);

    // ---- favourites / playlists mutations (v0.4) ----
    void seedFavorites();                                 // liked-ids mirror at login
    void toggleLikeCurrent();                              // heart on the transport
    void likeTrack(const QString &trackId, bool like);    // one-shot like/unlike
    void setLikeButton(bool liked);                       // paint the heart
    void refreshLikeButton();                             // and the hearts in the tables
    void addTrackToPlaylist(const Track &t);
    void showAddToPlaylistPicker(const QString &name, const QJsonObject &selection,
                                 const QVector<Playlist> &ps);
    void pickPlaylist(const QString &name, const QJsonObject &selection);
    void previewPlaylistMove(int row);
    void retirePlaylistOrder();
    quint64 m_orderEpoch = 0; // retires menus even on a failed profile switch
    bool m_canMove = false;   // the songs shown are the whole playlist, in Deezer's order
    void removeFromCurrentPlaylist(const Track &t, int row);
    void openDownloads(const QString &kind = {}, const QString &id = {}, const QString &name = {});
    // Save a track for offline playback (premium-only): DZDownloadForOffline on a
    // worker and toast the result. The badge set is reloaded from the engine;
    // it is not a reason to skip the call. refreshOfflineIndicators repaints
    // the markers in the track tables, the queue panel and the now-playing badge.
    void downloadForOffline(const Track &t);
    // Reloads m_offlineIds from DZCacheJSON. Returns false, and keeps the
    // previous set, when DZCacheVersion moves during the read.
    bool reloadOfflineIds();
    void refreshOfflineIndicators();
    void downloadCurrentList();                           // tracks-page header button
    void updateListDownloadButton(bool liked = false);    // show/label that button
    void showPlaylistForm(const Playlist &playlist = {}, const QJsonObject &selection = {});
    QDialog *m_playlistForm = nullptr;
    void deletePlaylist(const Playlist &p);

    // ---- lyrics view (stack page) ----
    void openLyrics();                                   // current track (transport)
    void openLyricsFor(const QString &trackId, const QString &title);
    void loadLyrics(const QString &trackId, const QString &title);
    void renderLyrics(const QString &trackId, const QString &title,
                      const LyricsData &d);
    void updateLyricsHighlight(qint64 posMs);
    void playFromLine(QListWidgetItem *line);

    // ---- artist view (stack page) ----
    void openArtistForCurrent();                         // current track's artist
    void openArtist(const QString &artistId);
    void renderArtist(const QByteArray &json);

    void showArtist(const QString &artistId); // without a way back

    // ---- details (details.cpp) ----
    // "Go to Artist", "Go to Album" and "Song Details" in the menu of a song.
    void addDetailActions(QMenu &menu, const Track &t, bool toAlbum = true);
    void goToAlbum(const QString &trackId);
    void openAlbumForCurrent();
    void loadReleases(const QString &artistId);
    void setReleases(int type, const QVector<Album> &releases);
    void fillReleases();

    // ---- Back ----
    // A page that another one opened on top of. All lists share one table, so a
    // list keeps its songs here and is found again as it was left.
    struct Place {
        int            page = 0;  // index in m_stack
        QString        header;    // the rest: only the track table (page 1)
        QVector<Track> tracks;
        QString        playlistId, playlistName, albumId, albumName;
        int            row = -1;
        QString        artistId;  // only the artist page (5)
        QString        genreId;   // only the charts (6), whose title is the header
        bool           canEdit = false, failed = false; // the track table again
        bool           canMove = false, liked = false;  // liked: these are the Liked Songs
        QString        cover;     // of the album or playlist, for a list saved offline
    };
    Place here() const;
    void  dropList();
    void  leavePage();               // remembers it for goBack()
    void  goBack();
    bool  isOpen(int page) const;    // the current one, or under it
    void  forgetPages();             // a sidebar section starts over
    void  leaveFlow();
    void  updateBack();
    void  openList(const Place &to); // fetches the songs of an album or playlist
    void  showList(const Place &p);
    void  refreshPage();             // F5

    // ---- flow / browse (all heavy work on a worker thread) ----
    void startLogin();
    void loginWith(const QByteArray &arl);
    void promptLogin(const QString &why = {}); // webview / manual-ARL login dialog
    void finishLogin(const QByteArray &acct); // post-login bring-up (shared path)
    void clearListenerUI();                   // reset visible queue/library on profile/account switch
    void openProfilePicker();                 // DZProfilesJSON -> Family picker dialog
    void showProfilePicker(const QVector<FamilyProfile> &profiles);
    void switchProfile(const QString &userId, const QString &name);
    void refreshHomeResume();                 // DZSessionJSON -> on-demand Resume card
    void resumeSavedSession();                // DZSessionResume -> adopt engine queue
    void onSidebarChanged(int row);
    void loadHome();
    void loadFavorites();
    void loadFlow();
    void startTrackRadio(const QString &trackId);
    void startArtistRadio(const QString &artistId);
    void startStation(const QString &id, const QString &name); // a radio of Explore
    void startMix(std::function<QByteArray()> fetch, const QString &title);
    void playMix(const QVector<Track> &tracks, const QString &title);
    void loadHistory();   // recently played + listening stats (history page)
    void loadCharts();
    void showCharts(const QString &genreId, const QString &name); // explore.cpp, as the next ones
    void openGenre(const QString &id, const QString &name);
    void loadExplore();
    void fillExplore();
    QLabel *failedLabel(const QString &text = tr("Couldn't load results")); // with Retry
    void showFailed(QLabel *label, bool nothingThere);
    void loadHomePicks();  // home.cpp, as the next ones
    void showHomePicks(const QJsonArray &sections);
    void openHomeCard(const QJsonObject &card);
    static Track trackOf(const QJsonObject &o);
    void loadPlaylists();
    void renderLibrary();
    void installLibraryAction(QListWidget *grid, QHBoxLayout *header);
    void refreshLibraryActions();
    bool owns(const Playlist &p) const;
    void editPlaylist(int listener, QByteArray action, QByteArray item, QByteArray value,
                      QString success, QString failure);

    bool outdated(int listener) const; // of an answer: listener is m_listenerGen when it was asked for
    QByteArray m_listenerKey;
    QString m_libraryUser;
    QJsonObject m_library;
    QTabBar *m_shelves = nullptr;
    QLabel *m_shelfStatus = nullptr;
    QPushButton *m_retryShelf = nullptr;
    int m_libraryRequest = 0;
    bool m_libraryBusy = false;
    bool m_reloadLibrary = false;
    QVector<Album> m_savedAlbums;
    QVector<ArtistInfo> m_followedArtists;
    int m_likeVersion = 0;
    QSet<QString> m_pendingLikes;
    QVector<std::function<void()>> m_libraryUpdates;
    static QString playlistHeader(const Playlist &p);
    void openPlaylist(const Playlist &p);
    void openAlbum(const Album &a);
    void runSearch();     // search.cpp, as the next ones
    void showSearch();
    void keepSearch();
    void searchOn();
    void addFound(int kind, const QJsonObject &answer, bool fresh);
    void addFoundTracks(const QJsonArray &tracks, bool fresh);
    void followLink();    // the field has a Deezer link: open it
    // A resolved link. False when this app does not open that kind.
    bool openResolvedLink(const QString &kind, const QString &id);
    // An episode link is not the show already on screen, so it does not borrow that name.
    void playLinkedEpisode(const QString &id);

    // ---- podcasts (v0.4) ----
    void runPodcastSearch();
    void showSavedPodcasts();
    void showLatestEpisodes();
    void requestPodcastShelf(QJsonObject edit = {}, bool markersOnly = false);
    void renderPodcastGrid(const QJsonArray &rows);
    void renderEpisodes();
    void updatePodcastActions();
    bool activeEpisode(const QString &id) const;
    void skipEpisode(int seconds);
    void skipBack();
    void skipForward();
    void startEpisode(const QByteArray &id, qint64 duration);
    void openPodcast(const Podcast &p);
    void loadEpisodes();
    // Play a podcast episode via the plain-stream path. showName supplies the
    // now-playing "artist" line; empty falls back to m_currentPodcastName (the
    // open podcast's title). History replay passes the show name from the entry.
    void playEpisode(const Episode &e, const QString &showName = QString());

    // ---- track table filling + async cover art ----
    // Row title as shown in every track table / the queue panel: the explicit "E"
    // badge (badgedTitle) plus a leading "downloaded" glyph when the track is
    // available offline (id in m_offlineIds).
    QString displayTitle(const Track &t) const;
    QString spokenTitle(const Track &t) const;
    void fillTrackTable(QTableWidget *table, const QVector<Track> &tracks, int from = 0);
    void markRow(QTableWidget *table, int row, const Track &t); // playing, liked, offline
    void refreshRowMarks();
    QListWidgetItem *addCard(QListWidget *list, const QString &text, const QString &artUrl);
    void fetchCover(const QString &url, const QModelIndex &index, int size);
    void fetchImage(const QString &url, std::function<void(const QImage &)> apply);

    // ---- engine queue sync (so remote controllers see + walk this queue) ----
    // syncQueueToEngine pushes the whole GUI queue (DZQueueSet) and aligns the
    // cursor (DZQueueSetIndex) on every (re)build; syncQueueIndex realigns just
    // the cursor on an index-only change. Once the cursor is aligned the ENGINE
    // owns natural-finish auto-advance (see tick()'s DZQueueIndex follow).
    void syncQueueToEngine();
    void syncQueueIndex();

    // ---- Up-Next queue editor (right-side dock) ----
    // buildQueueDock builds the dock (list + Clear / move / remove controls);
    // refreshQueuePanel re-renders it from the engine queue (DZQueueJSON, with the
    // GUI's m_queue as the fallback + authority). The edit ops mutate BOTH the GUI
    // model (m_queue/m_queueIndex — the playback source of truth) and the engine
    // mirror (DZQueueRemove / DZQueueMove / DZQueueInsertNext), then realign the
    // cursor to the actually-playing track so a reorder/removal never desyncs
    // playback. queueJumpTo double-click-plays a row; queueAppend / queueClear go
    // through the whole-queue push (DZQueueSet via syncQueueToEngine).
    void buildQueueDock();
    void refreshQueuePanel();
    void queueJumpTo(int row);
    void queueRemoveAt(int row);
    void queueMove(int from, int to);
    void queueInsertNext(const Track &t);   // "Play next"
    void queueAppend(const Track &t);       // "Add to queue"
    void queueClear();
    void syncQueueCursor();                 // clamp + push remapped cursor to engine
    bool castingNow() const { return !m_castAddr.isEmpty(); }
    bool deviceRefusesSongs(); // says so in the status bar
    const QVector<Track> &shownQueue() const { return castingNow() ? m_castQueue : m_queue; }
    int shownQueueIndex() const { return castingNow() ? m_castQueueIndex : m_queueIndex; }
    // Peer edit. Runs off the UI thread, then re-reads one snapshot. Does not
    // write m_queue. okText is shown only when the id sequence changes.
    void castQueueEdit(std::function<void()> edit, bool indexOnly, const QString &okText);

    // ---- playback ----
    void playFrom(const QVector<Track> &list, int index);
    void playCurrent();
    void togglePause();
    void next();
    void prev();
    void considerAutoplay();
    void askAutoplay();
    void startSimilar(const Track &seed);
    void setVolume(int percent);
    void setNowPlaying(const Track &t);
    // Paint the repeat/shuffle toggles for a given engine state. The click/toggle
    // handlers command the engine; tick() calls these to reconcile the buttons
    // with engine truth (phone remote / control API / routed device) — they emit
    // nothing to the engine (shuffle blocks signals to avoid a feedback command).
    void applyRepeatButton(int mode);   // 0 off, 1 all, 2 one
    void applyShuffleButton(bool on);
    void tick();
    // Gapless/crossfade: the deterministic (non-shuffle) next index, and a
    // preload of that track so the engine can swap to it seamlessly on finish.
    int  nextIndexDeterministic() const;
    void preloadNext();
    bool autoTransitionEnabled() const { return m_gapless || m_crossfadeMs > 0; }

    // ---- OpenDeezer Connect (LAN device picker) ----
    void openConnectPicker();                                   // discover, then show
    void showConnectPicker(const QVector<ConnectDevice> &devices,
                           const QString &connectedAddr, const QJsonObject &tailnet);
    void connectDevice(const QString &addr, const QString &name);
    // The device at addr only accepts paired controllers: ask for the 6-digit
    // code its phone remote shows, trade it with DZPairDevice and connect again.
    // refused = the previous code was not accepted (the prompt says so).
    void promptPairing(const QString &addr, const QString &name, bool refused);
    void disconnectDevice();                                    // back to this computer
    void refreshConnectButton();                               // paint from DZConnectedDevice

    // ---- OS integration: MPRIS media controls, tray, settings ----
    void setupMpris();
    void setupTray();
    void openSettings();
    void openRecommendations(QWidget *parent);
    void openPhoneRemote();

    // ---- update check (v1.5.1): once per launch, background, non-intrusive.
    // Never blocks startup and never downloads/installs anything — it only
    // offers a link to the GitHub release page.
    void checkForUpdates();
    void showUpdateBanner(const QString &latest, const QString &url,
                          const QString &notes);
    void applyAccount(const QByteArray &json);
    // Login failed because the machine is offline — swap the whole UI to a
    // blocking "No Internet" page whose Retry button re-runs startLogin().
    void showNoInternet();
    // Cached songs on that page, for a launch without a network (DZOfflineMode).
    // refreshOfflineList fills the section from DZCacheJSON and shows it only when
    // the engine is in offline mode and the cache lists a track;
    // refreshOfflineControls (from tick()) paints its play/pause button and marks
    // the playing song.
    void refreshOfflineList();
    void refreshOfflineControls(int state);
    void applyQuality(int level);
    void applyReplayGain(bool on);
    void applyAudioDevice(const QString &deviceId);
    void applyGapless(bool on);
    void applyCrossfade(int ms);
    void quitApp();
    QString settingsPath() const;
    void restoreWindow();   // size, sidebar and Up Next as they were left (layout.cpp)
    void saveWindow();

    // ---- widgets ----
    // Top-level stack: the full app UI (index 0) plus the lazily-appended
    // No-Internet retry page, selected by pointer (setCurrentWidget) so its exact
    // index doesn't matter.
    QStackedWidget*m_rootStack      = nullptr;
    QWidget       *m_noInternetPage = nullptr;   // "No Internet" retry page
    QWidget       *m_offlineBox     = nullptr;   // its cached-songs section (hidden unless offline mode has tracks)
    QListWidget   *m_offlineList    = nullptr;   // one row per cached song (activate to play)
    QToolButton   *m_offlinePlayBtn = nullptr;   // play/pause for that list
    QListWidget   *m_sidebar       = nullptr;
    QStackedWidget*m_stack         = nullptr;

    // "Up Next" queue editor dock (right dock area) + its list of queue rows.
    QSplitter     *m_splitter      = nullptr;
    bool           m_queueWanted   = true;    // show Up Next at login
    QDockWidget   *m_queueDock     = nullptr;
    QListWidget   *m_queueList     = nullptr;

    // Central widget's top-level layout — the update banner inserts itself at
    // row 0 above the sidebar/content splitter, and removes itself on dismiss.
    QVBoxLayout   *m_centralLayout = nullptr;
    QFrame        *m_updateBanner  = nullptr;   // non-null while the banner is shown

    // home page (stack index 0)
    QLabel        *m_homeGreeting      = nullptr;
    QFrame        *m_resumeCard        = nullptr; // on-demand Resume banner (DZSessionJSON)
    QLabel        *m_resumeDetail      = nullptr;
    QPushButton   *m_resumeBtn         = nullptr;
    QWidget       *m_homePicks         = nullptr; // the sections of Deezer; without any, the charts:
    QJsonArray     m_homePicksShown;
    QElapsedTimer  m_homePicksRead;               // since Deezer was asked
    QLabel        *m_homeTracksTitle   = nullptr;
    QListWidget   *m_homeTracksRail    = nullptr;
    QListWidget   *m_homePlaylistsRail = nullptr;

    QAction       *m_switchProfileAction = nullptr;

    QLabel        *m_tracksHeader  = nullptr;
    AlbumLine     *m_albumLine     = nullptr;   // under it
    // What did not load says so on its page, with Retry.
    QLabel        *m_tracksFailed = nullptr, *m_homeFailed = nullptr,
                  *m_podcastsFailed = nullptr, *m_episodesFailed = nullptr;
    QTableWidget  *m_trackTable    = nullptr;
    QListWidget   *m_playlistGrid  = nullptr;
    QLineEdit     *m_searchEdit    = nullptr;
    QTableWidget  *m_searchTrackTable = nullptr;
    static constexpr int kSearchKinds = 5;      // songs, albums, artists, playlists, podcasts
    QAbstractItemView *m_searchLists[kSearchKinds] = {}; // the first one is m_searchTrackTable
    QTabWidget    *m_searchTabs    = nullptr;
    QLabel        *m_searchFailed = nullptr, *m_searchNothing = nullptr;
    QWidget       *m_recent        = nullptr;   // the last searches, under the empty field
    QListWidget   *m_recentList    = nullptr;
    QTimer        *m_searchPause   = nullptr;   // runs from the last letter to the search
    int            m_searchGen     = 0;         // drops answers to older text
    bool           m_searchError = false, m_searchMore = false; // failed; more is on its way
    QString        m_searched;                  // what the results are for
    QJsonObject    m_searchNext;                // where each type goes on
    QSet<QString>  m_searchIds;                 // what the tabs have, "album12"

    // lyrics page
    QLabel        *m_lyricsTitle   = nullptr;
    QListWidget   *m_lyricsList    = nullptr;   // one item per line (synced or plain)

    // artist page
    QLabel        *m_artistName    = nullptr;
    QLabel        *m_artistFans    = nullptr;
    QLabel        *m_artistAvatar  = nullptr;
    QTableWidget  *m_artistTopTable    = nullptr;
    static constexpr int kReleaseTypes = 4;     // albums, EPs, singles, compilations
    QListWidget   *m_releaseGrids[kReleaseTypes] = {};
    QListWidget   *m_artistRelatedGrid = nullptr;
    QTabWidget    *m_artistTabs    = nullptr;

    // charts page (tracks table + albums/artists/playlists grid)
    QTableWidget  *m_chartsTrackTable = nullptr;
    QListWidget   *m_chartsResults    = nullptr;
    QTabWidget    *m_chartsTabs       = nullptr;
    QToolButton   *m_chartsBack       = nullptr;   // from a genre
    QLabel        *m_chartsTitle = nullptr, *m_chartsFailed = nullptr;
    QString        m_genreId;                      // empty: all music

    // Explore
    QTabWidget    *m_exploreTabs     = nullptr;
    QListWidget   *m_exploreGrids[3] = {};         // albums, genres, radios
    QLabel        *m_exploreFailed   = nullptr;
    QJsonObject    m_explore;                      // what they show

    // podcasts pages
    QLineEdit     *m_podcastSearchEdit = nullptr;
    QListWidget   *m_podcastGrid       = nullptr;   // shows grid
    QLabel        *m_podcastTitle      = nullptr;   // episodes page header
    QListWidget   *m_episodeList       = nullptr;   // episodes of the open show

    // history page (recently played + listening stats)
    QTableWidget  *m_historyTable    = nullptr;     // recently played (play by id)
    HistoryPeriod *m_historyPeriod   = nullptr;     // 7 days, 30 days, all time
    QLabel        *m_statsTotal      = nullptr;     // total listening time in it
    QListWidget   *m_statsTopTracks  = nullptr;     // top tracks (play by id)
    QListWidget   *m_statsTopArtists = nullptr;     // top artists (informational)

    QToolButton   *m_addAlbumBtn = nullptr;
    QPushButton   *m_saveQueueBtn = nullptr;
    // "Download album"/"Download playlist" button in the tracks-page header,
    // shown only while an album or playlist is displayed (premium-gated).
    QPushButton   *m_downloadListBtn = nullptr;
    QToolButton   *m_copyListBtn = nullptr;     // Copy link for that album or playlist

    QToolButton *m_prevBtn = nullptr, *m_playBtn = nullptr, *m_nextBtn = nullptr;
    // The speed of podcast episodes, which the engine keeps. The button takes the place of
    // the heart while one plays here; the menu is in the Playback menu too.
    QToolButton *m_speedBtn = nullptr;
    QMenu       *m_speedMenu = nullptr;
    QMenu       *speedMenu();
    void         syncSpeed(bool episode);
    bool         episodeHere() const;
    QToolButton *m_likeBtn = nullptr;
    QToolButton *m_connectBtn = nullptr;        // OpenDeezer Connect device picker
    QToolButton *m_shuffleBtn = nullptr, *m_repeatBtn = nullptr;
    QSlider     *m_seek = nullptr, *m_vol = nullptr;
    QLabel      *m_nowPlaying = nullptr, *m_cover = nullptr,
                *m_posLabel = nullptr, *m_durLabel = nullptr;
    QLabel      *m_explicitBadge = nullptr;  // styled "E" tag shown for explicit tracks
    QLabel      *m_previewBadge  = nullptr;  // styled "Preview" tag while DZIsPreview()==1
    QLabel      *m_offlineBadge  = nullptr;  // styled "Offline" tag when the current track is saved offline
    QTimer      *m_poll = nullptr;

    // ---- data ----
    // home page data
    QVector<Track>    m_homeTracks;
    QVector<Playlist> m_homePlaylists;

    QVector<Track>    m_tableTracks;    // rows currently shown in m_trackTable
    QVector<Track>    m_searchTracks;   // rows currently shown in m_searchTrackTable
    QVector<Playlist> m_playlists;

    // charts data (backs m_chartsTrackTable + m_chartsResults)
    QVector<Track>      m_chartsTracks;
    QVector<Album>      m_chartsAlbums;
    QVector<ArtistInfo> m_chartsArtists;
    QVector<Playlist>   m_chartsPlaylists;

    // podcasts data
    QJsonObject m_podcastShelf;
    Podcast m_openShow;
    QPushButton *m_followShow = nullptr, *m_markEpisode = nullptr;
    QToolButton *m_copyShow = nullptr;
    QLabel *m_feedNotice = nullptr;
    int m_gridRequest = 0, m_episodeRequest = 0, m_shelfRequest = 0;
    bool m_savedShows = true, m_latestEpisodes = false, m_podcastSaving = false;
    bool m_reloadPodcasts = false, m_shelfLoading = false, m_episodeLoading = false;
    int m_feedMissing = 0;
    QString m_activeEpisodeId;
    qint64 m_progressVersion = 0;
    bool m_episodeStarting = false;
    QVector<Podcast> m_podcasts;
    QVector<Episode> m_episodes;
    QString          m_currentPodcastId;
    QString          m_currentPodcastName;   // shown as the now-playing "artist"

    // history page data (both play by id through playFrom)
    QVector<Track>   m_historyTracks;        // rows of m_historyTable
    QVector<Track>   m_statsTrackList;       // backs m_statsTopTracks

    // Liked-songs ids known to the UI. There is no is-liked query, so this is a
    // best-effort local mirror: seeded from the Liked Songs view and updated on
    // every like/unlike so the heart reflects state for known tracks.
    QSet<QString> m_likedIds;
    // Track ids DZCacheJSON lists. Tick reloads this when DZCacheVersion moves.
    // It is not proof the body is still there: downloadForOffline asks the engine.
    QSet<QString> m_offlineIds;
    int           m_mixGen = 0;             // playback requests survive browsing, not listener changes
    // Last published DZCacheVersion. -1 means the next tick must read again.
    qint64 m_cacheVersion = -1;
    QString       m_currentPlaylistId;       // set while the shared table shows a playlist
    QString       m_currentPlaylistName;     // its display name (batch-download message)
    bool          m_currentPlaylistCanEdit = false; // own or collaborative: tracks may be removed
    QString       m_currentAlbumId;          // set while the shared table shows an album
    QString       m_currentAlbumName;        // its display name (batch-download message)

    // lyrics state
    QHash<QString, LyricsData> m_lyricsCache;       // parsed lyrics, keyed by track id
    QVector<qint64>            m_lyricsTimes;        // per-row start time (synced only)
    QString m_lyricsShownId;        // track currently rendered in the lyrics page
    QString m_lyricsRequestedId;    // most recent fetch target (guards re-fetch)
    bool    m_lyricsIsSynced = false;
    bool    m_lyricsFollowsPlayback = false; // auto-refetch when the track changes
    int     m_lyricsActiveRow = -1;          // highlighted line, or -1
    int     m_lyricsGen       = 0;           // guards async lyrics results

    // artist state
    QString             m_currentArtistId;   // artist on the artist page ("Start radio")
    QVector<Track>      m_artistTopTracks;
    QVector<Album>      m_releases[kReleaseTypes]; // rows of m_releaseGrids
    QVector<ArtistInfo> m_artistRelated;

    QVector<Place> m_back;          // the pages under the current one
    int            m_listGen = 0;   // drops the songs of a list that is no longer wanted
    QAction       *m_backAction = nullptr;
    QToolButton   *m_tracksBack = nullptr;

    // No-Internet page: the cached songs it lists (same order as m_offlineList),
    // whether that section is live (tick() then runs without a login) and the id
    // of the row currently marked as playing.
    QVector<Track> m_offlineTracks;
    bool           m_offlineActive = false;
    QString        m_offlineMarkedId;

    QVector<Track> m_queue;             // the list this window sends
    int            m_queueIndex = -1;
    // Peer queue shown in the dock while casting. m_queue is not replaced with
    // it: the peer is often the one track just sent, and adopting that would
    // stop the album.
    QVector<Track> m_castQueue;
    int            m_castQueueIndex = -1;
    qint64         m_seenQueueVersion = -1;
    bool           m_queuePushInFlight = false;
    bool           m_castEditInFlight = false;
    Track          m_current;
    bool           m_hasCurrent = false;
    bool           m_currentIsEpisode = false; // podcast episode (plain-stream path)

    bool m_loggedIn   = false;
    bool m_signingIn  = false;                // loginWith is under way
    bool m_loginOpen  = false;                // the login dialog
    QByteArray m_savedArl;                    // it came while that was open
    bool m_hasPlayed  = false;          // guards DZSessionSave against unplayed sessions
    bool m_profileSwitching = false;    // re-entrancy guard for Family profile switch
    int  m_listenerGen = 0;             // bumped on profile/account switch to drop stale worker replies
    bool m_seeking    = false;          // true while the user drags the seek slider
    int  m_lastFinished = 0;            // last DZFinishedCount() seen (auto-advance)
    int  m_lastAutoplayMiss = 0;
    QPointer<QMessageBox> m_autoplayOffer; // "The queue ended", while it asks
    bool m_autoplayBusy = false;
    int  m_playGen    = 0;              // bumped per track start; guards now-playing cover
    bool m_shuffle    = false;
    int  m_repeat     = 0;              // 0 off, 1 all, 2 one

    std::function<void(bool playing)> m_syncPlayback; // brings the Playback menu up to date
    int               m_volumeBeforeMute = 0;

    // Volume sender state (see setVolume): latest requested percent + whether
    // a sender worker is alive. Atomics — read/written from worker threads.
    std::atomic<int>  m_pendingVol{100};
    std::atomic<bool> m_volInFlight{false};

    // ---- OS integration state ----
    MprisController *m_mpris       = nullptr;   // session-bus media controls
    QSystemTrayIcon *m_tray        = nullptr;   // background / close-to-tray
    QString          m_lastStatus;              // dedupe MPRIS PlaybackStatus
    QString          m_connectName;             // friendly name of the connected device
    int              m_connectScan = 0; // a Connect discovery scan is in flight
    QString          m_castAddr;                // last DZConnectedDevice() seen (tick diff)
    QLabel          *m_castLabel = nullptr;     // status-bar "Playing on <device>" indicator
    int              m_quality     = 0;         // 0 Normal, 1 High, 2 HiFi
    bool             m_replayGain  = false;     // loudness normalization (DZReplayGain)
    bool             m_closeToTray = true;      // honour close-to-tray setting
    bool             m_gapless     = false;     // gapless playback (DZGapless)
    int              m_crossfadeMs = 0;         // crossfade duration ms (DZCrossfadeMS)

    // ---- account tier (DZAccountJSON) ----
    QString m_accountName, m_accountOffer;      // shown in About / status bar
    bool    m_canHq       = false;              // plan allows MP3 320
    bool    m_canHifi     = false;              // plan allows FLAC
    bool    m_premium     = false;              // paid plan (gates Download; drives previews)
    bool    m_haveAccount = false;              // DZAccountJSON parsed OK
    QLabel *m_freeHint    = nullptr;            // status-bar "Free · standard quality (128 kbps)" hint
    bool             m_forceQuit   = false;     // set by an explicit Quit
    bool             m_trayHintShown = false;   // first hide-to-tray notice

    // Cover-art fetches run on a dedicated bounded pool so a burst of downloads
    // never starves playback/browse work on the global pool.
    QHash<int, QPersistentModelIndex> m_covers; // the rows waiting for one, see fetchCover
    int         m_coverId = 0;
    QThreadPool m_artPool;
};
