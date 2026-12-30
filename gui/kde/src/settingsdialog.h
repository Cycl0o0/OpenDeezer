// OpenDeezer — Settings dialog.
//
// A modal dialog with a list of pages. Every change applies at once, so it only
// has a Close button. What belongs to this app (quality, output device, tray …)
// is kept in ~/.config/opendeezer/settings.ini and signalled to MainWindow; the
// rest (equalizer, downloads, caches, ads, remote control) is the engine's own
// state, read from it and handed back to it here.
#pragma once

#include <functional>

#include <QDialog>
#include <QJsonArray>
#include <QJsonObject>
#include <QSet>
#include <QString>
#include <QVector>

QT_BEGIN_NAMESPACE
class QComboBox;
class QCheckBox;
class QFormLayout;
class QLayout;
class QLineEdit;
class QLabel;
class QListWidget;
class QPushButton;
class QSlider;
class QStackedWidget;
class QTimer;
QT_END_NAMESPACE

// One output device row, parsed from DZAudioDevicesJSON by MainWindow and passed
// into the dialog. id "" means the system default device.
struct AudioDevice {
    QString id;
    QString name;
    bool    isDefault = false;
};

class SettingsDialog : public QDialog {
    Q_OBJECT
public:
    // iniPath  = absolute path to ~/.config/opendeezer/settings.ini.
    // devices  = current output devices (from DZAudioDevicesJSON).
    // currentDeviceId = the engine's selected device (DZCurrentAudioDevice).
    // premium  = MainWindow's m_premium; the "Disable ads" row is shown only when
    //            false (Free accounts), since Premium has no ads to disable.
    // listener = the DZListenerKey of who is on screen, for the library files.
    SettingsDialog(const QString &iniPath,
                   const QVector<AudioDevice> &devices,
                   const QString &currentDeviceId,
                   bool premium,
                   const QByteArray &listener,
                   QWidget *parent = nullptr);

    // Read persisted values (used by MainWindow at startup, without a dialog).
    static int     loadQuality(const QString &iniPath); // 0=Normal,1=High,2=HiFi
    static bool    loadReplayGain(const QString &iniPath);
    static bool    loadCloseToTray(const QString &iniPath);
    static QString loadOutputDevice(const QString &iniPath); // "" = default
    static bool    loadGapless(const QString &iniPath);
    static int     loadCrossfadeMs(const QString &iniPath);  // 0/3000/6000/12000

signals:
    void listenerChanging();
    void qualityChanged(int level);       // 0=MP3_128, 1=MP3_320, 2=FLAC
    void replayGainChanged(bool on);      // loudness normalization toggle
    void closeToTrayChanged(bool on);
    void outputDeviceChanged(const QString &deviceId); // "" = default
    void gaplessChanged(bool on);
    void crossfadeChanged(int ms);
    void recommendationsRequested();
    void cacheChanged(); // emitted after removing a cached track or clearing cache

protected:
    bool eventFilter(QObject *o, QEvent *e) override; // the wheel, see addPage
    void keyPressEvent(QKeyEvent *e) override;

private:
    QWidget *playbackPage(const QVector<AudioDevice> &devices, const QString &currentDeviceId);
    QWidget *equalizerPage();
    QWidget *downloadsPage(const QByteArray &listener);
    QWidget *remotePage();
    QWidget *generalPage(bool premium);
    void addPage(std::initializer_list<const char *> icons, const QString &title, QWidget *page);
    void addField(QFormLayout *form, const QString &name, QWidget *field, QLayout *row = nullptr);
    void store(const char *key, const QVariant &value); // in settings.ini
    void applyDownloadDir();
    void applyControlConfig(); // pushes enable/LAN/token to the engine live
    void showPhoneRemote();
    void addTailnetRows(QFormLayout *form);
    // change gets the settings as they are saved and returns those to save.
    void applyTailnet(std::function<QJsonObject(QJsonObject)> change, bool adds = false);
    void showTailnet(const QJsonObject &status);
    // This computer as a player of the tailnet: its address, or why there is none.
    void showTailnetPlayer(const QJsonObject &status);
    void pairTailnetDevice();
    void applySleepTimer();    // pushes the chosen sleep-timer preset to the engine live
    void refreshCacheList();   // populates the offline cache list from DZCacheJSON
    void removeSelectedCached();
    void clearCache();
    void checkForUpdates();    // on-demand DZCheckUpdateJSON; shows the result inline
    void refreshEQ();          // (re)seeds every EQ control from DZEQJSON
    void flushEQ();            // pushes coalesced slider edits via DZSetEQJSON
    static void sendEQ(const QJsonObject &o); // one partial DZSetEQJSON update

    QString         m_iniPath;
    QListWidget    *m_pages       = nullptr;
    QStackedWidget *m_stack       = nullptr;
    QComboBox      *m_sleepTimer  = nullptr; // Off / 15 / 30 / 45 / 60 min / End of track
    QLabel      *m_cacheSummary   = nullptr; // offline cache usage / status from DZCacheJSON
    QListWidget *m_cacheList      = nullptr; // cached tracks playable offline
    QByteArray   m_listener;                 // whose tracks those are, empty offline
    QPushButton *m_cacheRemoveBtn = nullptr;
    QPushButton *m_cacheClearBtn  = nullptr;
    QLineEdit   *m_downloadDir    = nullptr; // engine-owned (DZDownloadDir/DZSetDownloadDir)
    QString      m_appliedDownloadDir;

    // ---- Equalizer (v1.7) ----
    // Engine-owned state (DZEQJSON / DZSetEQJSON), applied live —
    // nothing here is persisted through m_iniPath.
    static constexpr int kEQBands = 10;
    QCheckBox *m_eqOn                 = nullptr;
    QComboBox *m_eqPreset             = nullptr; // core presets + a trailing "Custom" entry
    QSlider   *m_eqSliders[kEQBands]  = {};      // vertical band sliders, value = dB * 10
    QSlider   *m_eqPreamp             = nullptr; // horizontal output trim, value = dB * 10
    QCheckBox *m_eqMono               = nullptr; // mono downmix — on the Playback page (independent of EQ on/off)
    QTimer    *m_eqFlush              = nullptr; // 33 ms coalescing for per-pixel slider drags
    QSet<int>  m_eqDirtyBands;                   // bands edited since the last flush
    bool       m_eqPreampDirty        = false;
    bool       m_eqLoading            = false;   // guard: widgets are being seeded from the engine
    int        m_eqCustomIdx          = -1;      // combo index of the "Custom" entry

    // ---- About / manual update check (v1.5.1) ----
    QPushButton *m_checkUpdatesBtn   = nullptr;
    QLabel      *m_updateResult      = nullptr;
    QPushButton *m_updateDownloadBtn = nullptr;
    QString      m_updateUrl;                 // release page from the last successful check

    // Remote control (control API + phone remote) — read from / applied to the
    // engine directly, not persisted through m_iniPath.
    QCheckBox *m_ctrlEnable   = nullptr;
    QCheckBox *m_ctrlLan      = nullptr;
    QLineEdit *m_ctrlToken    = nullptr;
    QCheckBox *m_phoneRemote  = nullptr;
    QCheckBox *m_requirePairing = nullptr; // DZRequirePairing/DZSetRequirePairing
    // Last state pushed via DZSetControlConfig (seeded from the engine), see
    // applyControlConfig.
    bool    m_appliedCtrlEnable = false;
    bool    m_appliedCtrlLan    = false;
    QString m_appliedCtrlToken;

    // Where Connect finds players: this network, or the user's tailnet. tailnet.json, shared
    // with the terminal client.
    QFormLayout *m_tailnetForm    = nullptr;
    QComboBox   *m_tailnetWhere   = nullptr;
    QCheckBox   *m_tailnetSearch  = nullptr;
    QLabel      *m_tailnetSearchHint = nullptr;
    QListWidget *m_tailnetPeers   = nullptr;
    QPushButton *m_tailnetRemove  = nullptr;
    QLayout     *m_tailnetPeerRow = nullptr;
    QLineEdit   *m_tailnetAddress = nullptr;
    QLayout     *m_tailnetAddressRow = nullptr;
    QLabel      *m_tailnetNote    = nullptr; // what is wrong, or what the environment sets
    QComboBox   *m_tailnetHost    = nullptr; // who may control this computer
    QLabel      *m_tailnetHostHint = nullptr;
    QLabel      *m_tailnetState   = nullptr;
    QPushButton *m_tailnetPair    = nullptr;
    QPushButton *m_tailnetRevoke  = nullptr;
    QPushButton *m_tailnetRetry   = nullptr;
    QWidget     *m_tailnetButtons = nullptr;
    QTimer      *m_tailnetPoll    = nullptr; // it starts and stops by itself
    QWidget     *m_tailnetAllow   = nullptr; // a check box for each thing paired devices may do
    int          m_tailnetTurn    = 0;       // the last change; earlier answers are not shown
};
