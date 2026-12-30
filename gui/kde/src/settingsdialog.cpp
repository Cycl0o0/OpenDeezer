#include "layout.h"
#include "libraryfiles.h"
#include "settingsdialog.h"
#include "theme.h"

#include <QAbstractItemView>
#include <QAccessible>
#include <QApplication>
#include <QCheckBox>
#include <QComboBox>
#include <QCoreApplication>
#include <QDesktopServices>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFormLayout>
#include <QFrame>
#include <QGridLayout>
#include <QGroupBox>
#include <QFutureWatcher>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QKeyEvent>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QLocale>
#include <QMessageBox>
#include <QPixmap>
#include <QPointer>
#include <QPushButton>
#include <QScrollArea>
#include <QSettings>
#include <QSignalBlocker>
#include <QSlider>
#include <QSpinBox>
#include <QStackedWidget>
#include <QThreadPool>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>
#include <QtConcurrent>

#include <atomic>
#include <memory>
#include <utility> // std::as_const

// The Go engine's C API — only the remote-control calls are needed here
// (DZFree, to release DZControlConfigJSON's result, comes along with the
// header). Same include the other secondary KDE source files use.
extern "C" {
#include "libdeezercore.h"
}

// Remote-control settings (control API + phone remote). Redeclared here (like
// mainwindow.cpp does for its own additions) so the dialog still builds
// against an older generated header; identical redeclarations are harmless.
extern "C" int  DZAutoplay(void);
extern "C" void DZSetAutoplay(int on);
extern "C" char *DZControlConfigJSON(void); // {"enabled","addr","token","lan","running"}
extern "C" void  DZSetControlConfig(int enabled, char *addr, char *token);
extern "C" int DZListeningSetting(int option);
extern "C" int DZSetListeningSetting(int option, int on);
extern "C" void  DZWebRemoteSetEnabled(int on);   // 1=enable, 0=disable
extern "C" char *DZWebRemoteInfoJSON(void);       // {"enabled":bool,...}
// Whether other devices must pair with the phone remote's 6-digit code before
// they can control this one. Persisted engine-side, off by default, applies
// live. DZSetRequirePairing returns 1 when saved.
extern "C" int   DZRequirePairing(void);
extern "C" int   DZSetRequirePairing(int on);
// Tailscale: DZTailnetStatusJSON has the settings, shared with the terminal client, and which
// of them the environment decides. DZApplyTailnetConfig saves any of them and returns "" or an
// English error text; it blocks. Free both with DZFree.
extern "C" char *DZTailnetStatusJSON(void);
extern "C" char *DZApplyTailnetConfig(char *js);
// This computer as a player: a single-use code for five minutes ("" when it is none; free with
// DZFree), the end of every pairing, and the address of its remote as a PNG (free with
// DZFreeBytes; NULL when no browser may control it).
extern "C" char *DZTailnetPair(void);
extern "C" void  DZTailnetRevoke(void);
extern "C" unsigned char *DZTailnetQRPNG(int *outLen);

// v1.5.1 addition. Checks GitHub for a newer release; never downloads or
// installs anything. Result is a malloc'd JSON string — free with DZFree.
extern "C" char *DZCheckUpdateJSON(void); // {"current","latest","hasUpdate","url","notes"}

// Sleep timer. Pause after `minutes` (auto fade-out), or when the current track
// ends if endOfTrack != 0; minutes<=0 & endOfTrack==0 cancels. Applied live on
// change (like the remote-control group) — it's a transient engine action, not
// a persisted playback setting.
extern "C" void      DZSetSleepTimer(int minutes, int endOfTrack);
extern "C" void      DZCancelSleepTimer(void);
extern "C" int       DZSleepTimerActive(void);        // 1/0
extern "C" int       DZSleepTimerEndOfTrack(void);    // 1/0
extern "C" long long DZSleepTimerRemainingMS(void);

// Equalizer + mono downmix (v1.7). DSP, persistence (the engine's eq.json)
// and the band/preset tables all live in the core; the dialog only mirrors
// the state and applies edits live, like the remote-control group.
extern "C" char *DZEQJSON(void);        // {"enabled","mono","preampDb","gainsDb":[10],"preset","bands":[10],"presets":[...]}
extern "C" int   DZSetEQJSON(char *js); // partial update, every key optional; 1 = ok

// Download folder — engine-owned (like the remote-control group), seeded from
// DZDownloadDir and applied via DZSetDownloadDir. Redeclared here so the dialog
// still builds against an older generated header; identical redeclarations are
// harmless. DZDownloadDir's result is malloc'd — free with DZFree.
extern "C" char *DZDownloadDir(void);       // current default download folder
extern "C" int   DZSetDownloadDir(char *path); // 1 = ok, 0 = fail; "" = reset to default

// Ad control (Free accounts only). Persisted engine-side. Redeclared here so
// the dialog still builds against an older generated header; identical
// redeclarations are harmless. DZAdsDisabled reports the current state (1/0);
// DZSetAdsDisabled sets + persists it (1/0).
extern "C" int DZAdsDisabled(void);
extern "C" int DZSetAdsDisabled(int disabled);

// Raw-stream disk cache budget (v2.2.0), engine-owned + persisted in media.json.
// Redeclared here so the dialog still builds against an older generated header;
// identical redeclarations are harmless. DZMediaCacheMB reports the current
// budget in megabytes (0 = cache off); DZSetMediaCacheMB saves a new budget
// (0 or negative disables it) and applies it at once. Both return the value / 1|0 ok.
extern "C" int DZMediaCacheMB(void);
extern "C" int DZSetMediaCacheMB(int mb);

// v4.0.0 offline cache inspection (list, remove, clear). Free DZCacheJSON's
// result with DZFree.
extern "C" char *DZCacheJSON(void);
extern "C" int   DZCacheRemove(char *trackID);
extern "C" int   DZCacheClear(void);

namespace {
const char *kKeyQuality    = "audio/qualityLevel"; // int: 0=128, 1=320, 2=FLAC
const char *kKeyReplayGain = "audio/replayGain";   // bool: loudness normalization
const char *kKeyTray       = "behavior/closeToTray";
const char *kKeyDevice     = "audio/outputDevice"; // string: device id ("" = default)
const char *kKeyGapless    = "audio/gapless";      // bool: gapless playback
const char *kKeyCrossfade  = "audio/crossfadeMs";  // int: 0/3000/6000/12000

QSettings openIni(const QString &path) { return QSettings(path, QSettings::IniFormat); }

// Take ownership of a malloc'd C string from a DZ*JSON call, copy it into a
// QByteArray and release the C buffer with DZFree (mirrors mainwindow.cpp).
QByteArray takeJson(char *s) {
    QByteArray b;
    if (s) {
        b = QByteArray(s);
        DZFree(s);
    }
    return b;
}

// Compact band-frequency label under an EQ slider: "31", "63", … "1k", "16k".
QString eqBandLabel(double hz) {
    if (hz >= 1000)
        return QString::number(hz / 1000) + QStringLiteral("k");
    return QString::number(int(hz));
}

// Preset combo text from the core's wire name: "bass-boost" -> "Bass Boost".
QString eqPresetLabel(const QString &name) {
    QStringList words = name.split(QLatin1Char('-'));
    for (QString &w : words)
        if (!w.isEmpty())
            w[0] = w[0].toUpper();
    return words.join(QLatin1Char(' '));
}

// A reopened Settings read must wait for an already submitted account change.
// The worker owns only the command and its cancellation flag, never the dialog.
QThreadPool *accountFilterPool() {
    static QThreadPool pool;
    static const auto configured = [] { pool.setMaxThreadCount(1); return true; }();
    Q_UNUSED(configured);
    return &pool;
}

class AccountFilter : public QGroupBox {
public:
    AccountFilter(SettingsDialog *dialog, const QByteArray &key)
        : QGroupBox(SettingsDialog::tr("Filter AI-generated content")), listener(key), name(title()) {
        auto *layout = new QVBoxLayout(this);
        toggle = new QCheckBox(name);
        toggle->hide();
        layout->addWidget(toggle, 0, Qt::AlignLeading);
        notice = new QLabel;
        notice->setWordWrap(true);
        layout->addWidget(notice);
        refresh = new QPushButton(SettingsDialog::tr("Refresh"));
        refresh->setAutoDefault(false);
        refresh->hide();
        layout->addWidget(refresh, 0, Qt::AlignLeading);
        connect(toggle, &QCheckBox::clicked, this, [this](bool on) {
            if (confirmed && !busy && on != value) submit(on ? "enable" : "disable");
        });
        connect(refresh, &QPushButton::clicked, this, [this] { submit("read"); });
        connect(dialog, &QDialog::finished, this, &AccountFilter::retire);
        connect(dialog, &SettingsDialog::listenerChanging, this, &AccountFilter::retire);
        submit("read");
    }

    ~AccountFilter() override { active->store(false); }

private:
    const QByteArray listener;
    const QString name; // the switch has an underlined letter in it
    const std::shared_ptr<std::atomic_bool> active = std::make_shared<std::atomic_bool>(true);
    QCheckBox *toggle;
    QLabel *notice;
    QPushButton *refresh;
    bool busy = false;
    bool confirmed = false;
    bool value = false;

    void retire() {
        active->store(false);
        hide();
    }

    void submit(QByteArray action) {
        if (busy || !active->load()) return;
        busy = true;
        confirmed = false;
        const bool reading = action == "read";
        setTitle(name);
        toggle->hide();
        refresh->hide();
        notice->setText(reading ? SettingsDialog::tr("Loading filter setting…") : SettingsDialog::tr("Saving…"));
        auto *watcher = new QFutureWatcher<QJsonObject>(this);
        connect(watcher, &QFutureWatcher<QJsonObject>::finished, this, [this, watcher, reading] {
            watcher->deleteLater();
            if (!active->load()) return;
            busy = false;
            const auto reply = watcher->result();
            const auto status = reply.value("status").toString();
            const auto enabled = reply.value("enabled");
            if (status == "listener" || takeJson(DZListenerKey()) != listener) {
                retire();
                return;
            }
            if ((status == "ok" || status == "different") && enabled.isBool()) {
                value = enabled.toBool();
                confirmed = true;
                toggle->setChecked(value);
                setTitle(QString());
                toggle->show();
                notice->setText(status == "different"
                    ? SettingsDialog::tr("Deezer returned a different setting. The switch shows the current value.")
                    : SettingsDialog::tr("This filter applies to your Deezer account."));
                return;
            }
            if (reading)
                notice->setText(SettingsDialog::tr("Couldn’t load the filter setting."));
            else if (status == "rejected")
                notice->setText(SettingsDialog::tr("Deezer rejected this change. Refresh to check the setting."));
            else
                notice->setText(SettingsDialog::tr("The change may have gone through. Refresh to check the setting."));
            refresh->show();
        });
        watcher->setFuture(QtConcurrent::run(accountFilterPool(), [key = listener, action, valid = active]() mutable {
            if (!valid->load()) return QJsonObject{};
            return QJsonDocument::fromJson(takeJson(DZAIContentFilterJSON(key.data(), action.data()))).object();
        }));
    }
};

} // namespace

int SettingsDialog::loadQuality(const QString &iniPath) {
    QSettings s = openIni(iniPath);
    int v = s.value(kKeyQuality, 0).toInt(); // default: Normal (MP3_128)
    return v < 0 ? 0 : (v > 2 ? 2 : v);
}

bool SettingsDialog::loadReplayGain(const QString &iniPath) {
    QSettings s = openIni(iniPath);
    return s.value(kKeyReplayGain, false).toBool(); // default: off
}

bool SettingsDialog::loadCloseToTray(const QString &iniPath) {
    QSettings s = openIni(iniPath);
    return s.value(kKeyTray, true).toBool();      // default: keep playing in tray
}

QString SettingsDialog::loadOutputDevice(const QString &iniPath) {
    QSettings s = openIni(iniPath);
    return s.value(kKeyDevice, QString()).toString(); // default: system default
}

bool SettingsDialog::loadGapless(const QString &iniPath) {
    QSettings s = openIni(iniPath);
    return s.value(kKeyGapless, false).toBool();  // default: off
}

int SettingsDialog::loadCrossfadeMs(const QString &iniPath) {
    QSettings s = openIni(iniPath);
    int v = s.value(kKeyCrossfade, 0).toInt();    // default: off
    return v < 0 ? 0 : v;
}

namespace {
// Small print under a setting.
QLabel *hint(const QString &text) {
    auto *l = new QLabel(text);
    l->setWordWrap(true);
    QFont f = l->font();
    f.setPointSize(qMax(1, f.pointSize() - 1));
    l->setFont(f);
    return l;
}

void addMnemonics(QWidget *page) {
    QString used;
    for (QWidget *w : page->findChildren<QWidget *>()) {
        if (auto *l = qobject_cast<QLabel *>(w)) {
            if (l->buddy())
                l->setText(withMnemonic(l->text(), used));
        } else if (auto *b = qobject_cast<QAbstractButton *>(w)) {
            b->setText(withMnemonic(b->text(), used));
        }
    }
}
} // namespace

SettingsDialog::SettingsDialog(const QString &iniPath,
                               const QVector<AudioDevice> &devices,
                               const QString &currentDeviceId, bool premium,
                               const QByteArray &listener, QWidget *parent)
    : QDialog(parent), m_iniPath(iniPath) {
    setWindowTitle(tr("OpenDeezer Settings"));
    setModal(true);

    m_pages = new QListWidget;
    m_pages->setAccessibleName(tr("Categories"));
    m_pages->setIconSize(QSize(22, 22));
    m_pages->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    m_stack = new QStackedWidget;
    connect(m_pages, &QListWidget::currentRowChanged, m_stack, &QStackedWidget::setCurrentIndex);

    addPage({"media-playback-start"}, tr("Playback"), playbackPage(devices, currentDeviceId));
    addPage({"view-media-equalizer", "adjustlevels", "audio-card"}, tr("Equalizer"), equalizerPage());
    addPage({"folder-download", "folder-downloads", "folder"}, tr("Downloads and cache"), downloadsPage(listener));
    addPage({"network-wireless"}, tr("Remote control"), remotePage());
    addPage({"configure", "preferences-system"}, tr("General"), generalPage(premium));
    m_pages->setFixedWidth(m_pages->sizeHintForColumn(0) + 2 * m_pages->frameWidth() + 24);
    m_pages->setCurrentRow(0);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close);
    buttons->button(QDialogButtonBox::Close)->setAutoDefault(false);
    connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
    // What is still being typed or dragged when the window closes counts too.
    connect(this, &QDialog::finished, this, [this] {
        flushEQ();
        applyDownloadDir();
        applyControlConfig();
    });

    auto *body = new QHBoxLayout;
    body->addWidget(m_pages);
    body->addWidget(m_stack, 1);
    auto *outer = new QVBoxLayout(this);
    outer->addLayout(body, 1);
    outer->addWidget(buttons);
    resize(m_pages->width() + fontMetrics().averageCharWidth() * 90, 480);
}

void SettingsDialog::addPage(std::initializer_list<const char *> icons, const QString &title,
                             QWidget *page) {
    addMnemonics(page);
    // The wheel scrolls the page; it changes a setting only after a click on it.
    for (QWidget *w : page->findChildren<QWidget *>()) {
        if (auto *b = qobject_cast<QPushButton *>(w))
            b->setAutoDefault(false); // see keyPressEvent
        if (qobject_cast<QComboBox *>(w) || qobject_cast<QAbstractSlider *>(w) ||
            qobject_cast<QAbstractSpinBox *>(w)) {
            w->setFocusPolicy(Qt::StrongFocus);
            w->installEventFilter(this);
        }
    }
    auto *scroll = new QScrollArea;
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setFocusPolicy(Qt::NoFocus);
    scroll->setWidget(page);
    m_stack->addWidget(scroll);
    m_pages->addItem(new QListWidgetItem(theme::icon(icons), title));
}

bool SettingsDialog::eventFilter(QObject *o, QEvent *e) {
    if (e->type() == QEvent::Wheel && !static_cast<QWidget *>(o)->hasFocus()) {
        e->ignore();
        return true;
    }
    return QDialog::eventFilter(o, e);
}

// Return finishes a text field and presses the button that has the focus. A dialog
// would press its default button as well, and close or reset something.
void SettingsDialog::keyPressEvent(QKeyEvent *e) {
    if (e->key() != Qt::Key_Return && e->key() != Qt::Key_Enter)
        return QDialog::keyPressEvent(e);
    if (auto *b = qobject_cast<QPushButton *>(focusWidget()))
        b->click();
}

// "Crossfade:" on screen, "Crossfade" to a screen reader. `row` is the field, or
// the layout it shares with a button.
void SettingsDialog::addField(QFormLayout *form, const QString &name, QWidget *field, QLayout *row) {
    field->setAccessibleName(name);
    //: A label in front of its field, with the punctuation of the language.
    auto *label = new QLabel(tr("%1:").arg(name));
    label->setBuddy(field);
    if (row)
        form->addRow(label, row);
    else
        form->addRow(label, field);
}

void SettingsDialog::store(const char *key, const QVariant &value) {
    QSettings s = openIni(m_iniPath);
    s.setValue(QLatin1String(key), value);
}

QWidget *SettingsDialog::playbackPage(const QVector<AudioDevice> &devices,
                                      const QString &currentDeviceId) {
    auto *page = new QWidget;
    auto *form = new QFormLayout(page);

    auto *quality = new QComboBox;
    quality->addItem(tr("Normal — MP3 128 kbps"), 0);
    quality->addItem(tr("High — MP3 320 kbps"), 1);
    quality->addItem(tr("HiFi — FLAC lossless"), 2);
    quality->setCurrentIndex(loadQuality(m_iniPath));
    connect(quality, &QComboBox::currentIndexChanged, this, [this, quality] {
        const int level = quality->currentData().toInt();
        store(kKeyQuality, level);
        emit qualityChanged(level);
    });
    addField(form, tr("Streaming quality"), quality);

    // The current selection prefers the engine's active device, then the system default.
    auto *device = new QComboBox;
    if (devices.isEmpty()) {
        device->addItem(tr("System default"), QString());
    } else {
        for (const AudioDevice &d : devices) {
            QString label = d.name.isEmpty() ? tr("System default") : d.name;
            if (d.isDefault)
                label += tr("  (default)");
            device->addItem(label, d.id);
        }
        int sel = device->findData(currentDeviceId);
        if (sel < 0)
            for (int i = 0; i < devices.size(); ++i)
                if (devices[i].isDefault) { sel = i; break; }
        if (sel >= 0)
            device->setCurrentIndex(sel);
    }
    connect(device, &QComboBox::currentIndexChanged, this, [this, device] {
        const QString id = device->currentData().toString();
        store(kKeyDevice, id);
        emit outputDeviceChanged(id);
    });
    addField(form, tr("Output device"), device);

    // Crossfade overlaps adjacent tracks; gapless butts them with no silence.
    // Both rely on the engine preloading the next track.
    auto *crossfade = new QComboBox;
    crossfade->addItem(tr("Off"), 0);
    crossfade->addItem(tr("3 seconds"), 3000);
    crossfade->addItem(tr("6 seconds"), 6000);
    crossfade->addItem(tr("12 seconds"), 12000);
    crossfade->setCurrentIndex(qMax(0, crossfade->findData(loadCrossfadeMs(m_iniPath))));
    connect(crossfade, &QComboBox::currentIndexChanged, this, [this, crossfade] {
        const int ms = crossfade->currentData().toInt();
        store(kKeyCrossfade, ms);
        emit crossfadeChanged(ms);
    });
    addField(form, tr("Crossfade"), crossfade);

    // Pauses after N minutes (auto fade-out) or at the end of the current track.
    // Not persisted: a live, transient engine action.
    m_sleepTimer = new QComboBox;
    m_sleepTimer->addItem(tr("Off"), 0);
    m_sleepTimer->addItem(tr("15 minutes"), 15);
    m_sleepTimer->addItem(tr("30 minutes"), 30);
    m_sleepTimer->addItem(tr("45 minutes"), 45);
    m_sleepTimer->addItem(tr("60 minutes"), 60);
    m_sleepTimer->addItem(tr("End of track"), -1);
    // Reflect the engine's current sleep-timer state; a running countdown is
    // snapped up to the nearest preset for display.
    if (DZSleepTimerActive()) {
        if (DZSleepTimerEndOfTrack()) {
            m_sleepTimer->setCurrentIndex(m_sleepTimer->findData(-1));
        } else {
            const long long remMin = (DZSleepTimerRemainingMS() + 59999) / 60000;
            int sel = -1;
            for (int m : {15, 30, 45, 60})
                if (remMin <= m) { sel = m_sleepTimer->findData(m); break; }
            m_sleepTimer->setCurrentIndex(sel < 0 ? m_sleepTimer->findData(60) : sel);
        }
    }
    connect(m_sleepTimer, &QComboBox::currentIndexChanged, this, &SettingsDialog::applySleepTimer);
    addField(form, tr("Sleep timer"), m_sleepTimer);

    auto *gapless = new QCheckBox(tr("Gapless playback"));
    gapless->setChecked(loadGapless(m_iniPath));
    connect(gapless, &QCheckBox::toggled, this, [this](bool on) {
        store(kKeyGapless, on);
        emit gaplessChanged(on);
    });
    form->addRow(QString(), gapless);

    auto *replayGain = new QCheckBox(tr("Normalize loudness (ReplayGain)"));
    replayGain->setChecked(loadReplayGain(m_iniPath));
    connect(replayGain, &QCheckBox::toggled, this, [this](bool on) {
        store(kKeyReplayGain, on);
        emit replayGainChanged(on);
    });
    form->addRow(QString(), replayGain);

    // Engine-owned (DZAutoplay).
    auto *autoplay = new QCheckBox(tr("Autoplay"));
    autoplay->setChecked(DZAutoplay() != 0);
    connect(autoplay, &QCheckBox::toggled, this, [](bool on) { DZSetAutoplay(on ? 1 : 0); });
    form->addRow(QString(), autoplay);
    auto *autoplayHint = hint(tr("Keep playing similar tracks when the queue ends."));
    autoplay->setAccessibleDescription(autoplayHint->text());
    form->addRow(QString(), autoplayHint);

    // Engine-owned, part of the EQ state, but it works with the equalizer off
    // too, so it sits with the other output options. Seeded by refreshEQ().
    m_eqMono = new QCheckBox(tr("Mono audio (downmix to one channel)"));
    connect(m_eqMono, &QCheckBox::toggled, this, [this](bool on) {
        if (!m_eqLoading)
            sendEQ({{QStringLiteral("mono"), on}});
    });
    form->addRow(QString(), m_eqMono);
    return page;
}

// The DSP, persistence (eq.json, debounced engine-side) and preset tables all live
// in the core, so the page only mirrors DZEQJSON and pushes edits via DZSetEQJSON.
QWidget *SettingsDialog::equalizerPage() {
    auto *page = new QWidget;
    auto *outer = new QVBoxLayout(page);
    m_eqOn = new QCheckBox(tr("Equalizer"));
    outer->addWidget(m_eqOn);

    // Everything but the switch, greyed out while it is off.
    auto *box = new QWidget;
    box->setEnabled(false); // the switch starts unchecked
    connect(m_eqOn, &QCheckBox::toggled, box, &QWidget::setEnabled);
    auto *lay = new QVBoxLayout(box);
    lay->setContentsMargins(0, 0, 0, 0);
    outer->addWidget(box, 1);

    auto *form = new QFormLayout;
    auto *presetRow = new QHBoxLayout;
    m_eqPreset = new QComboBox; // populated from the core's list by refreshEQ()
    auto *reset = new QPushButton(tr("Reset"));
    presetRow->addWidget(m_eqPreset, 1);
    presetRow->addWidget(reset);
    addField(form, tr("Preset"), m_eqPreset, presetRow);
    lay->addLayout(form);

    // Slider units are dB × 10 so preset gains like 2.5 dB land exactly; band
    // labels come from the core's "bands" table rather than being hardcoded here.
    auto gainText = [](int v) {
        return (v > 0 ? QStringLiteral("+") : QString()) + QString::number(v / 10.0, 'f', 1);
    };
    auto setUp = [this](QSlider *sl) {
        sl->setRange(-120, 120); // ±12 dB
        sl->setPageStep(10);     // 1 dB
        sl->setTickInterval(60); // marks every 6 dB, including one at 0
    };
    const QJsonArray hz =
        QJsonDocument::fromJson(takeJson(DZEQJSON())).object().value("bands").toArray();
    auto *bands = new QWidget;
    bands->setLayoutDirection(Qt::LeftToRight); // low to high in every language
    auto *grid = new QGridLayout(bands);
    grid->setContentsMargins(0, 0, 0, 0);
    const int column = fontMetrics().horizontalAdvance(QStringLiteral("+12.0")) + 4;
    for (int i = 0; i < kEQBands; ++i) {
        auto *sl = new QSlider(Qt::Vertical);
        setUp(sl);
        sl->setTickPosition(QSlider::TicksBothSides);
        sl->setMinimumHeight(140);
        m_eqSliders[i] = sl;
        auto *value = new QLabel;
        value->setAlignment(Qt::AlignCenter);
        auto *freq = new QLabel(eqBandLabel(hz.at(i).toDouble()));
        freq->setAlignment(Qt::AlignCenter);
        grid->setColumnMinimumWidth(i, column);
        grid->addWidget(value, 0, i);
        grid->addWidget(sl, 1, i, Qt::AlignHCenter);
        grid->addWidget(freq, 2, i);

        // The slider counts in tenths of a decibel, which means nothing when
        // spoken, so its name carries the band and the real gain.
        const QString band = tr("%1 Hz").arg(int(hz.at(i).toDouble()));
        auto describe = [sl, band, value, gainText](int v) {
            value->setText(gainText(v));
            sl->setAccessibleName(band + QStringLiteral(", ") + tr("%1 dB").arg(v / 10.0));
        };
        describe(0);

        // valueChanged fires per pixel while dragging — mark the band dirty
        // and let the 33 ms timer coalesce the engine calls (~30/s max).
        connect(sl, &QSlider::valueChanged, this, [this, i, describe](int v) {
            describe(v);
            if (m_eqLoading)
                return;
            // A manual band edit flips the engine's preset to "custom";
            // mirror that locally without re-firing the preset handler.
            m_eqLoading = true;
            m_eqPreset->setCurrentIndex(m_eqCustomIdx);
            m_eqLoading = false;
            m_eqDirtyBands.insert(i);
            if (!m_eqFlush->isActive())
                m_eqFlush->start();
        });
    }
    grid->setRowStretch(1, 1);
    lay->addWidget(bands, 1);

    // Output trim under the bands, same ±12 dB range and dB×10 units.
    auto *preampForm = new QFormLayout;
    auto *preampRow  = new QHBoxLayout;
    m_eqPreamp = new QSlider(Qt::Horizontal);
    setUp(m_eqPreamp);
    m_eqPreamp->setTickPosition(QSlider::TicksBelow);
    auto *preampValue = new QLabel;
    preampValue->setMinimumWidth(fontMetrics().horizontalAdvance(tr("%1 dB").arg(QStringLiteral("+12.0"))));
    preampRow->addWidget(m_eqPreamp, 1);
    preampRow->addWidget(preampValue);
    addField(preampForm, tr("Preamp"), m_eqPreamp, preampRow);
    lay->addLayout(preampForm);

    m_eqFlush = new QTimer(this);
    m_eqFlush->setSingleShot(true);
    m_eqFlush->setInterval(33);
    connect(m_eqFlush, &QTimer::timeout, this, &SettingsDialog::flushEQ);

    connect(m_eqOn, &QCheckBox::toggled, this, [this](bool on) {
        if (!m_eqLoading)
            sendEQ({{QStringLiteral("enabled"), on}});
    });
    // Another set of gains altogether: edits still waiting must not follow it.
    auto replaceGains = [this](const QJsonObject &eq) {
        m_eqDirtyBands.clear();
        sendEQ(eq);
        refreshEQ(); // mirror all ten
    };
    connect(m_eqPreset, &QComboBox::currentIndexChanged, this, [this, replaceGains](int idx) {
        if (!m_eqLoading && idx != m_eqCustomIdx) // "Custom" is a state, not a command
            replaceGains({{QStringLiteral("preset"), m_eqPreset->itemData(idx).toString()}});
    });
    connect(reset, &QPushButton::clicked, this, [this, replaceGains] {
        m_eqPreampDirty = false;
        replaceGains({{QStringLiteral("preset"), QStringLiteral("flat")},
                      {QStringLiteral("preampDb"), 0}});
    });
    auto describePreamp = [this, preampValue, gainText](int v) {
        preampValue->setText(tr("%1 dB").arg(gainText(v)));
        m_eqPreamp->setAccessibleName(tr("Preamp") + QStringLiteral(", ") + tr("%1 dB").arg(v / 10.0));
    };
    describePreamp(0);
    connect(m_eqPreamp, &QSlider::valueChanged, this, [this, describePreamp](int v) {
        describePreamp(v);
        if (m_eqLoading)
            return;
        m_eqPreampDirty = true;
        if (!m_eqFlush->isActive())
            m_eqFlush->start();
    });

    // Seed every EQ control, the mono checkbox of the Playback page included, from
    // the engine — another client may have changed the state since last time.
    refreshEQ();
    return page;
}

QWidget *SettingsDialog::downloadsPage(const QByteArray &listener) {
    m_listener = listener;
    auto *page = new QWidget;
    auto *root = new QVBoxLayout(page);
    auto *form = new QFormLayout;
    root->addLayout(form);

    // Engine-owned (DZDownloadDir / DZSetDownloadDir). An empty field means "use
    // the engine's shared default folder".
    m_downloadDir = new QLineEdit;
    m_downloadDir->setPlaceholderText(tr("Default folder"));
    if (char *d = DZDownloadDir()) {
        m_downloadDir->setText(QString::fromUtf8(d));
        DZFree(d);
    }
    m_appliedDownloadDir = m_downloadDir->text();
    connect(m_downloadDir, &QLineEdit::editingFinished, this, &SettingsDialog::applyDownloadDir);
    auto *browse = new QPushButton(tr("Browse…"));
    browse->setAccessibleName(tr("Choose download folder"));
    connect(browse, &QPushButton::clicked, this, [this] {
        const QString dir = QFileDialog::getExistingDirectory(
            this, tr("Choose download folder"), m_downloadDir->text());
        if (!dir.isEmpty()) {
            m_downloadDir->setText(dir);
            applyDownloadDir();
        }
    });
    auto *dirRow = new QHBoxLayout;
    dirRow->addWidget(m_downloadDir, 1);
    dirRow->addWidget(browse);
    addField(form, tr("Download folder"), m_downloadDir, dirRow);

    // Engine-owned raw-stream disk cache (media.json). A change applies at once.
    auto *mediaCache = new QSpinBox;
    mediaCache->setRange(0, 65536);             // MB; 0 = cache disabled
    mediaCache->setSingleStep(128);
    mediaCache->setSuffix(tr(" MB"));
    mediaCache->setSpecialValueText(tr("Off")); // shown at the minimum (0)
    mediaCache->setKeyboardTracking(false);     // the number typed, not each digit of it
    mediaCache->setValue(DZMediaCacheMB());
    connect(mediaCache, &QSpinBox::valueChanged, this, [this](int mb) {
        DZSetMediaCacheMB(mb);
        refreshCacheList(); // on or off, and with less room maybe fewer tracks
        emit cacheChanged();
    });
    addField(form, tr("Stream cache"), mediaCache);
    mediaCache->setAccessibleName(tr("Stream cache size in megabytes"));
    form->addRow(QString(), hint(tr("Caches decoded streams on disk to avoid "
                                    "re-downloading. Applies immediately.")));

    // Tracks cached on disk for zero-network offline playback (DZCacheJSON /
    // DZCacheRemove / DZCacheClear). cacheChanged() lets MainWindow refresh badges.
    auto *cacheBox = new QGroupBox(tr("Offline cache"));
    auto *cacheLay = new QVBoxLayout(cacheBox);
    m_cacheSummary = new QLabel;
    m_cacheSummary->setAccessibleName(tr("Offline cache summary"));
    m_cacheSummary->setWordWrap(true);
    cacheLay->addWidget(m_cacheSummary);

    m_cacheList = new QListWidget;
    m_cacheList->setAccessibleName(tr("Cached tracks"));
    m_cacheList->setSelectionMode(QAbstractItemView::SingleSelection);
    cacheLay->addWidget(m_cacheList, 1);

    auto *cacheBtnRow = new QHBoxLayout;
    m_cacheRemoveBtn = new QPushButton(tr("Remove selected"));
    m_cacheRemoveBtn->setAccessibleName(tr("Remove selected cached track"));
    m_cacheRemoveBtn->setEnabled(false);
    m_cacheClearBtn = new QPushButton(tr("Clear cache"));
    m_cacheClearBtn->setAccessibleName(tr("Clear offline cache"));
    m_cacheClearBtn->setEnabled(false);
    cacheBtnRow->addWidget(m_cacheRemoveBtn);
    cacheBtnRow->addWidget(m_cacheClearBtn);
    cacheBtnRow->addStretch(1);
    cacheLay->addLayout(cacheBtnRow);
    root->addWidget(cacheBox, 1);
    root->addWidget(new LibraryFiles(listener, this));

    connect(m_cacheList, &QListWidget::currentRowChanged, this, [this](int row) {
        QListWidgetItem *it = (row >= 0) ? m_cacheList->item(row) : nullptr;
        m_cacheRemoveBtn->setEnabled(it && !it->data(Qt::UserRole).toString().isEmpty());
    });
    connect(m_cacheRemoveBtn, &QPushButton::clicked, this,
            &SettingsDialog::removeSelectedCached);
    connect(m_cacheClearBtn, &QPushButton::clicked, this,
            &SettingsDialog::clearCache);
    connect(this, &SettingsDialog::listenerChanging, this, &SettingsDialog::refreshCacheList);
    refreshCacheList();
    return page;
}

// Talks to the engine directly: it toggles a live server.
QWidget *SettingsDialog::remotePage() {
    auto *page = new QWidget;
    auto *form = new QFormLayout(page);

    m_ctrlEnable = new QCheckBox(tr("Enable remote control"));
    form->addRow(QString(), m_ctrlEnable);

    m_ctrlLan = new QCheckBox(tr("Allow on local network (LAN)"));
    form->addRow(QString(), m_ctrlLan);

    m_ctrlToken = new QLineEdit;
    m_ctrlToken->setPlaceholderText(tr("None"));
    addField(form, tr("Access token"), m_ctrlToken);

    m_phoneRemote = new QCheckBox(tr("Enable Phone Remote"));
    form->addRow(QString(), m_phoneRemote);

    form->addRow(QString(), hint(tr(
        "Lets another OpenDeezer app or your phone control playback over the "
        "network.")));

    // It does not switch the phone remote on or off.
    m_requirePairing = new QCheckBox(tr("Require pairing"));
    m_requirePairing->setChecked(DZRequirePairing() != 0);
    form->addRow(QString(), m_requirePairing);
    form->addRow(QString(), hint(tr(
        "Other devices need the 6-digit code from the phone remote before they "
        "can control this one. A pairing lasts 12 hours and ends when this app "
        "restarts.")));

    const QJsonObject cfg = QJsonDocument::fromJson(takeJson(DZControlConfigJSON())).object();
    m_ctrlEnable->setChecked(cfg.value("enabled").toBool());
    m_ctrlLan->setChecked(cfg.value("lan").toBool());
    m_ctrlToken->setText(cfg.value("token").toString());
    m_appliedCtrlEnable = m_ctrlEnable->isChecked();
    m_appliedCtrlLan    = m_ctrlLan->isChecked();
    m_appliedCtrlToken  = m_ctrlToken->text();
    m_ctrlLan->setEnabled(m_appliedCtrlEnable);
    m_ctrlToken->setEnabled(m_appliedCtrlEnable);
    showPhoneRemote();

    connect(m_ctrlEnable, &QCheckBox::toggled, this, [this](bool on) {
        m_ctrlLan->setEnabled(on);
        m_ctrlToken->setEnabled(on);
        applyControlConfig();
    });
    connect(m_ctrlLan, &QCheckBox::toggled, this, &SettingsDialog::applyControlConfig);
    connect(m_ctrlToken, &QLineEdit::editingFinished, this, &SettingsDialog::applyControlConfig);
    connect(m_phoneRemote, &QCheckBox::toggled, this,
            [](bool on) { DZWebRemoteSetEnabled(on ? 1 : 0); });
    connect(m_requirePairing, &QCheckBox::toggled, this, [this](bool on) {
        if (DZSetRequirePairing(on ? 1 : 0))
            return;
        // Not saved: put the switch back, without running this handler again.
        const QSignalBlocker quiet(m_requirePairing);
        m_requirePairing->setChecked(!on);
    });
    addTailnetRows(form);
    return page;
}

// One of the lists in saved, with one more or one less.
static QJsonObject changed(const QJsonObject &saved, const QString &list, const QString &what, bool add) {
    QJsonArray all;
    for (const QJsonValue &v : saved.value(list).toArray())
        if (v.toString() != what)
            all.append(v);
    if (add)
        all.append(what);
    return QJsonObject{{list, all}};
}

void SettingsDialog::addTailnetRows(QFormLayout *form) {
    m_tailnetForm = form;
    m_tailnetWhere = new QComboBox;
    m_tailnetWhere->addItems({tr("On this network"), QStringLiteral("Tailscale")});
    addField(form, tr("Find devices"), m_tailnetWhere);
    form->addRow(QString(), hint(tr("With Tailscale, Connect lists the players below instead of "
                                    "searching your network.")));

    m_tailnetSearch = new QCheckBox(tr("Search my Tailscale devices"));
    form->addRow(QString(), m_tailnetSearch);
    m_tailnetSearchHint = hint(tr("Connect also lists the players it finds among them"));
    form->addRow(QString(), m_tailnetSearchHint);

    auto *peers = new QVBoxLayout;
    m_tailnetPeers = new QListWidget;
    m_tailnetPeers->setFixedHeight(5 * fontMetrics().height() + 2 * m_tailnetPeers->frameWidth());
    peers->addWidget(m_tailnetPeers);
    m_tailnetRemove = new QPushButton(tr("Remove selected"));
    peers->addWidget(m_tailnetRemove, 0, Qt::AlignLeft);
    m_tailnetPeerRow = peers;
    addField(form, tr("Players in your tailnet"), m_tailnetPeers, peers);

    auto *address = new QHBoxLayout;
    m_tailnetAddress = new QLineEdit;
    m_tailnetAddress->setPlaceholderText(QStringLiteral("https://desk.example.ts.net:8443"));
    address->addWidget(m_tailnetAddress, 1);
    auto *add = new QPushButton(tr("Add"));
    address->addWidget(add);
    m_tailnetAddressRow = address;
    addField(form, tr("Address of a player"), m_tailnetAddress, address);

    m_tailnetHost = new QComboBox;
    m_tailnetHost->addItem(tr("Off"), QStringLiteral("off"));
    m_tailnetHost->addItem(tr("A phone's browser"), QStringLiteral("remote"));
    m_tailnetHost->addItem(tr("Other OpenDeezer apps"), QStringLiteral("connect"));
    m_tailnetHost->addItem(tr("Both"), QStringLiteral("both"));
    addField(form, tr("Controlled from"), m_tailnetHost);
    m_tailnetHostHint = hint(tr("Lets your other devices control this computer through Tailscale, "
                                "after a pairing code. The HTTPS certificate puts this computer's "
                                "name in public logs."));
    form->addRow(QString(), m_tailnetHostHint);
    m_tailnetState = new QLabel;
    m_tailnetState->setWordWrap(true);
    m_tailnetState->setTextInteractionFlags(Qt::TextSelectableByMouse | Qt::TextSelectableByKeyboard);
    form->addRow(QString(), m_tailnetState);
    m_tailnetButtons = new QWidget;
    auto *buttons = new QVBoxLayout(m_tailnetButtons);
    buttons->setContentsMargins(0, 0, 0, 0);
    m_tailnetPair = new QPushButton(tr("Pair a device"));
    m_tailnetRevoke = new QPushButton(tr("Disconnect all devices"));
    m_tailnetRetry = new QPushButton(tr("Try again"));
    for (QPushButton *b : {m_tailnetPair, m_tailnetRevoke, m_tailnetRetry})
        buttons->addWidget(b, 0, Qt::AlignLeft);
    form->addRow(QString(), m_tailnetButtons);
    m_tailnetPoll = new QTimer(this);
    m_tailnetPoll->setInterval(1000);
    m_tailnetAllow = new QWidget;
    auto *allow = new QVBoxLayout(m_tailnetAllow);
    allow->setContentsMargins(0, 0, 0, 0);
    allow->addWidget(new QLabel(tr("Paired devices may also")));
    auto may = [this, allow](const QString &what, const QString &text) {
        auto *box = new QCheckBox(text);
        box->setObjectName(what);
        allow->addWidget(box);
        connect(box, &QCheckBox::toggled, this, [this, what](bool on) {
            applyTailnet([what, on](QJsonObject saved) {
                return changed(saved, QStringLiteral("allow"), what, on);
            });
        });
    };
    may(QStringLiteral("queue"), tr("See and change Up Next"));
    may(QStringLiteral("library"), tr("Choose songs"));
    allow->addWidget(hint(tr("From your library or a search. Another OpenDeezer then plays its own "
                             "queue here, as on your network.")));
    may(QStringLiteral("history"), tr("See what you played"));
    allow->addWidget(hint(tr("Without these they control what is playing. After a change every "
                             "device has to pair again.")));
    form->addRow(QString(), m_tailnetAllow);

    m_tailnetNote = new QLabel;
    m_tailnetNote->setWordWrap(true);
    form->addRow(QString(), m_tailnetNote);
    showTailnet(QJsonDocument::fromJson(takeJson(DZTailnetStatusJSON())).object());

    connect(m_tailnetWhere, &QComboBox::currentIndexChanged, this, [this](int i) {
        const QString provider = i == 1 ? QStringLiteral("system") : QStringLiteral("off");
        applyTailnet([provider](QJsonObject) { return QJsonObject{{"provider", provider}}; });
    });
    connect(m_tailnetSearch, &QCheckBox::toggled, this, [this](bool on) {
        const QString mode = on ? QStringLiteral("peers") : QStringLiteral("manual");
        applyTailnet([mode](QJsonObject) { return QJsonObject{{"discovery", mode}}; });
    });
    auto host = [this] {
        const QString who = m_tailnetHost->currentData().toString();
        applyTailnet([who](QJsonObject) { return QJsonObject{{"host", who}}; });
    };
    connect(m_tailnetHost, &QComboBox::currentIndexChanged, this, host);
    connect(m_tailnetRetry, &QPushButton::clicked, this, host); // saving it again starts it again
    connect(m_tailnetPair, &QPushButton::clicked, this, &SettingsDialog::pairTailnetDevice);
    connect(m_tailnetRevoke, &QPushButton::clicked, this, [this] {
        DZTailnetRevoke();
        m_tailnetNote->setPalette(QPalette());
        m_tailnetNote->setText(tr("Every device has to pair again."));
        m_tailnetNote->show();
    });
    connect(m_tailnetPoll, &QTimer::timeout, this, [this] {
        showTailnetPlayer(QJsonDocument::fromJson(takeJson(DZTailnetStatusJSON())).object());
    });
    connect(m_tailnetPeers, &QListWidget::currentRowChanged, m_tailnetRemove,
            [this](int row) { m_tailnetRemove->setEnabled(row >= 0); });
    connect(m_tailnetRemove, &QPushButton::clicked, this, [this] {
        const QListWidgetItem *it = m_tailnetPeers->currentItem();
        if (!it)
            return;
        applyTailnet([gone = it->text()](QJsonObject saved) {
            return changed(saved, QStringLiteral("peers"), gone, false);
        });
    });
    auto addTyped = [this] {
        const QString typed = m_tailnetAddress->text().trimmed();
        if (typed.isEmpty())
            return;
        applyTailnet([typed](QJsonObject saved) {
            return changed(saved, QStringLiteral("peers"), typed, true);
        }, true);
    };
    connect(m_tailnetAddress, &QLineEdit::returnPressed, this, addTyped);
    connect(add, &QPushButton::clicked, this, addTyped);
}

// What appears at the end of a page is usually below what is in view.
static void bringIntoView(QWidget *what) {
    QTimer::singleShot(0, what, [what] {
        for (QWidget *w = what; w; w = w->parentWidget())
            if (auto *scroll = qobject_cast<QScrollArea *>(w))
                scroll->ensureWidgetVisible(what);
    });
}

void SettingsDialog::applyTailnet(std::function<QJsonObject(QJsonObject)> change, bool adds) {
    // One at a time, each on what the one before it saved.
    static QThreadPool inOrder;
    inOrder.setMaxThreadCount(1);
    struct Answer { bool saved; QJsonObject status; };
    auto status = [] { return QJsonDocument::fromJson(takeJson(DZTailnetStatusJSON())).object(); };
    QtConcurrent::run(&inOrder, [change, status] {
        const QByteArray js = QJsonDocument(change(status().value("config").toObject()))
                                  .toJson(QJsonDocument::Compact);
        const bool saved = takeJson(DZApplyTailnetConfig(const_cast<char *>(js.constData()))).isEmpty();
        return Answer{saved, status()};
    }).then(qApp, [this, open = QPointer<SettingsDialog>(this), adds, turn = ++m_tailnetTurn](const Answer &a) {
        if (!open)
            return;
        if (a.saved && adds)
            m_tailnetAddress->clear();
        if (turn == m_tailnetTurn)
            showTailnet(a.status);
        if (a.saved)
            return;
        m_tailnetNote->setText(adds ? tr("Type the full HTTPS address the player shows.")
                                    : tr("Couldn't save the setting"));
        QPalette p;
        p.setColor(QPalette::WindowText, theme::errorText());
        m_tailnetNote->setPalette(p);
        m_tailnetNote->show();
        QAccessibleEvent alert(m_tailnetNote, QAccessible::Alert);
        QAccessible::updateAccessibility(&alert);
        bringIntoView(m_tailnetNote);
    });
}

// The engine checks an address and gives back its exact form, so the page is filled from its
// answer after every change.
void SettingsDialog::showTailnet(const QJsonObject &status) {
    const QJsonObject cfg = status.value("config").toObject();
    const QJsonArray fixed = status.value("managed").toArray();
    const bool on = cfg.value("provider").toString() == QLatin1String("system");
    const QSignalBlocker quietWhere(m_tailnetWhere), quietSearch(m_tailnetSearch);
    m_tailnetWhere->setCurrentIndex(on ? 1 : 0);
    m_tailnetWhere->setEnabled(!fixed.contains(QStringLiteral("provider")));
    m_tailnetSearch->setChecked(cfg.value("discovery").toString() == QLatin1String("peers"));
    m_tailnetSearch->setEnabled(!fixed.contains(QStringLiteral("discovery")));

    const int row = m_tailnetPeers->currentRow();
    m_tailnetPeers->clear();
    for (const QJsonValue &peer : cfg.value("peers").toArray())
        m_tailnetPeers->addItem(peer.toString());
    const int count = m_tailnetPeers->count();
    m_tailnetPeers->setCurrentRow(qBound(-1, row, count - 1));
    m_tailnetRemove->setEnabled(m_tailnetPeers->currentRow() >= 0);
    const bool search = on && status.value("canSuggest").toBool();
    m_tailnetForm->setRowVisible(m_tailnetSearch, search);
    m_tailnetForm->setRowVisible(m_tailnetSearchHint, search);
    m_tailnetForm->setRowVisible(m_tailnetPeerRow, on && count > 0);
    m_tailnetForm->setRowVisible(m_tailnetAddressRow, on);
    const bool peersFixed = fixed.contains(QStringLiteral("peers"));
    for (QLayout *layout : {m_tailnetPeerRow, m_tailnetAddressRow})
        for (int i = 0; i < layout->count(); ++i)
            if (QWidget *w = layout->itemAt(i)->widget(); w && peersFixed)
                w->setEnabled(false);
    const QSignalBlocker quietHost(m_tailnetHost);
    m_tailnetHost->setCurrentIndex(qMax(0, m_tailnetHost->findData(cfg.value("host").toString())));
    m_tailnetHost->setEnabled(!fixed.contains(QStringLiteral("host")));
    const bool canHost = on && status.value("canHost").toBool();
    m_tailnetForm->setRowVisible(m_tailnetHost, canHost);
    m_tailnetForm->setRowVisible(m_tailnetHostHint, canHost);
    const bool hosts = canHost && cfg.value("host").toString() != QLatin1String("off");
    m_tailnetForm->setRowVisible(m_tailnetAllow, hosts);
    for (QCheckBox *box : m_tailnetAllow->findChildren<QCheckBox *>()) {
        const QSignalBlocker quietBox(box);
        box->setChecked(cfg.value("allow").toArray().contains(box->objectName()));
        box->setEnabled(!fixed.contains(QStringLiteral("allow")));
    }
    hosts ? m_tailnetPoll->start() : m_tailnetPoll->stop();
    showTailnetPlayer(status);
    m_tailnetNote->setPalette(QPalette());
    m_tailnetNote->setText(fixed.isEmpty() ? QString() : tr("Partly set by environment variables."));
    m_tailnetNote->setVisible(!fixed.isEmpty());
}

void SettingsDialog::showTailnetPlayer(const QJsonObject &status) {
    const QString state = status.value("state").toString();
    const QString error = status.value("error").toString();
    const bool ready = state == QLatin1String("ready"), failed = state == QLatin1String("error");
    const bool starting = state == QLatin1String("starting");
    QString text;
    if (ready)
        text = status.value("origin").toString();
    else if (starting && m_tailnetState->text().startsWith(QLatin1String("https://")))
        text = m_tailnetState->text(); // again, at the same address: a longer text would move the boxes below
    else if (starting)
        text = tr("Starting. The first certificate can take a minute.");
    else if (error == QLatin1String("daemon"))
        text = tr("Tailscale does not answer. Check that it is running and that you may use it.");
    else if (error == QLatin1String("offline"))
        text = tr("This computer is not connected to Tailscale.");
    else if (error == QLatin1String("certificate"))
        text = tr("Tailscale gave no HTTPS certificate. Turn on MagicDNS and HTTPS certificates in "
                  "your tailnet, and allow yourself to get them on this computer.");
    else if (error == QLatin1String("interface"))
        text = tr("OpenDeezer cannot use the Tailscale network interface.");
    else if (error == QLatin1String("identity"))
        text = tr("Tailscale does not say who owns this computer.");
    else if (error == QLatin1String("changed"))
        text = tr("The name, address or owner of this computer in Tailscale has changed.");
    else if (error == QLatin1String("lan"))
        text = tr("First turn off the local network (LAN) and the phone remote above.");
    else if (failed)
        text = tr("This computer could not be made a player.");
    const bool changed = text != m_tailnetState->text();
    if (changed) {
        QPalette p;
        if (failed)
            p.setColor(QPalette::WindowText, theme::errorText());
        m_tailnetState->setPalette(p);
        m_tailnetState->setText(text);
        if (m_tailnetState->isVisible()) {
            QAccessibleEvent alert(m_tailnetState, QAccessible::Alert);
            QAccessible::updateAccessibility(&alert);
        }
    }
    // The engine does not open this computer to the local network as well.
    m_ctrlLan->setEnabled(!ready && !starting && m_ctrlEnable->isChecked());
    m_phoneRemote->setEnabled(!ready && !starting);
    for (QCheckBox *box : {m_ctrlLan, m_phoneRemote})
        box->setToolTip(ready || starting ? tr("Not while this computer is controlled through Tailscale.")
                                          : QString());
    m_tailnetState->setToolTip(failed ? status.value("errorText").toString() : QString());
    // Every change of the boxes below starts the player again. The buttons keep their place
    // meanwhile, or the next click on a box could meet "Disconnect all devices".
    for (QPushButton *b : {m_tailnetPair, m_tailnetRevoke}) {
        b->setVisible(ready || starting);
        b->setEnabled(ready);
    }
    m_tailnetRetry->setVisible(failed);
    m_tailnetForm->setRowVisible(m_tailnetState, !text.isEmpty());
    m_tailnetForm->setRowVisible(m_tailnetButtons, ready || starting || failed);
    // Not when the user has gone on to something else: the first certificate takes a while.
    if (changed && !text.isEmpty() && (m_tailnetHost->hasFocus() || m_tailnetRetry->hasFocus()))
        bringIntoView(m_tailnetButtons);
}

// The code, and what to do with it on the other device. The QR code holds the address only.
void SettingsDialog::pairTailnetDevice() {
    const QString code = QString::fromUtf8(takeJson(DZTailnetPair()));
    if (code.isEmpty())
        return; // it has just stopped: the page says why
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Pair a device"));
    dlg.setMinimumWidth(360);
    auto *v = new QVBoxLayout(&dlg);
    int size = 0;
    unsigned char *png = DZTailnetQRPNG(&size);
    QPixmap qr;
    if (png && size > 0)
        qr.loadFromData(png, uint(size), "PNG");
    if (png)
        DZFreeBytes(png);
    auto *what = new QLabel(qr.isNull()
        ? tr("Add this address in the other OpenDeezer, choose it in Connect and type the code. "
             "It works once, for five minutes.")
        : tr("Open this address on the phone and type the code. It works once, for five minutes."));
    if (m_tailnetHost->currentData().toString() == QLatin1String("both"))
        what->setText(what->text() + QLatin1Char('\n') +
                      tr("In another OpenDeezer, add the address without /remote."));
    what->setWordWrap(true);
    v->addWidget(what);
    if (!qr.isNull()) {
        auto *picture = new QLabel;
        picture->setPixmap(qr.scaled(200, 200, Qt::KeepAspectRatio, Qt::SmoothTransformation));
        picture->setAccessibleName(tr("QR code with the address of the remote"));
        v->addWidget(picture, 0, Qt::AlignHCenter);
    }
    auto *address = new QLabel(m_tailnetState->text() + (qr.isNull() ? QString() : QStringLiteral("/remote")));
    auto *digits = new QLabel(code);
    for (QLabel *l : {address, digits}) {
        l->setTextInteractionFlags(Qt::TextSelectableByMouse | Qt::TextSelectableByKeyboard);
        v->addWidget(l, 0, Qt::AlignHCenter);
    }
    QFont f = digits->font();
    f.setFamily(QStringLiteral("Monospace"));
    f.setStyleHint(QFont::Monospace);
    f.setPointSize(f.pointSize() + 10);
    f.setBold(true);
    digits->setFont(f);
    auto *close = new QDialogButtonBox(QDialogButtonBox::Close);
    v->addWidget(close);
    connect(close, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    QTimer used;
    connect(&used, &QTimer::timeout, &dlg, [&] {
        if (QJsonDocument::fromJson(takeJson(DZTailnetStatusJSON())).object().value("pairing").toBool())
            return;
        used.stop();
        digits->hide();
        what->setText(tr("This code was used or has expired."));
        QAccessibleEvent alert(what, QAccessible::Alert);
        QAccessible::updateAccessibility(&alert);
    });
    used.start(1000);
    dlg.exec();
}

QWidget *SettingsDialog::generalPage(bool premium) {
    auto *page = new QWidget;
    auto *root = new QVBoxLayout(page);

    auto *tray = new QCheckBox(tr("Keep playing in the background "
                                  "(close to tray)"));
    tray->setChecked(loadCloseToTray(m_iniPath));
    connect(tray, &QCheckBox::toggled, this, [this](bool on) {
        store(kKeyTray, on);
        emit closeToTrayChanged(on);
    });
    root->addWidget(tray);
    root->addWidget(hint(tr(
        "When enabled, closing the window hides it to the system tray and the "
        "music keeps playing. Use the tray icon to restore or quit.")));

    // Free accounts only: Premium has no ads. Reporting plays is what credits
    // artists and drives Deezer Free's ads; disabling it removes the ads but stops
    // play-reporting. Engine-owned and persisted (DZAdsDisabled / DZSetAdsDisabled).
    if (!premium) {
        auto *disableAds = new QCheckBox(tr("Disable ads"));
        disableAds->setChecked(DZAdsDisabled() != 0);
        connect(disableAds, &QCheckBox::toggled, this,
                [](bool on) { DZSetAdsDisabled(on ? 1 : 0); });
        root->addSpacing(8);
        root->addWidget(disableAds);
        root->addWidget(hint(tr(
            "Deezer Free is ad-supported. Reporting your plays — like the "
            "official app — credits artists and drives the ads. Disabling this "
            "removes ads but stops reporting your plays, which denies artists "
            "their play count and breaks Deezer's terms of use. Use at your own "
            "risk.")));
    }

    // Engine-owned, by number: private listening, then the two providers. A provider
    // that is not set up has no switch to turn.
    auto *sharing = new QGroupBox(tr("Listening privacy"));
    auto *sharingLay = new QVBoxLayout(sharing);
    const QString names[] = {tr("Private listening"), QStringLiteral("Last.fm"), QStringLiteral("ListenBrainz")};
    for (int i = 0; i < 3; ++i) {
        const int value = DZListeningSetting(i);
        auto *box = new QCheckBox(names[i]);
        box->setChecked(value == 1);
        box->setEnabled(value >= 0);
        connect(box, &QCheckBox::toggled, this, [box, i](bool on) {
            if (DZSetListeningSetting(i, on ? 1 : 0))
                return;
            const QSignalBlocker quiet(box);
            box->setChecked(DZListeningSetting(i) == 1);
        });
        sharingLay->addWidget(box);
    }
    sharingLay->addWidget(hint(tr("Private listening pauses both providers and Discord. Local history stays on. Set up providers in the terminal first. Changes apply immediately.")));
    root->addSpacing(8);
    root->addWidget(sharing);

    // Kept by Deezer for the account, not in this app.
    const QByteArray listener = takeJson(DZListenerKey());
    root->addSpacing(8);
    if (!listener.isEmpty())
        root->addWidget(new AccountFilter(this, listener));
    auto *recommendations = new QPushButton(tr("Tune my recommendations"));
    recommendations->setEnabled(!listener.isEmpty());
    connect(recommendations, &QPushButton::clicked, this, &SettingsDialog::recommendationsRequested);
    root->addWidget(recommendations, 0, Qt::AlignLeading);

    // On-demand release check (mirrors the background one MainWindow runs at
    // startup): never blocks, never downloads/installs anything — Download just
    // opens the GitHub release page in the browser.
    auto *aboutBox = new QGroupBox(tr("About"));
    auto *updRow   = new QHBoxLayout(aboutBox);
    m_checkUpdatesBtn = new QPushButton(tr("Check for Updates"));
    updRow->addWidget(m_checkUpdatesBtn);
    m_updateResult = new QLabel;
    m_updateResult->setWordWrap(true);
    updRow->addWidget(m_updateResult, 1);
    m_updateDownloadBtn = new QPushButton(tr("Download"));
    m_updateDownloadBtn->hide();
    updRow->addWidget(m_updateDownloadBtn);
    root->addSpacing(8);
    root->addWidget(aboutBox);
    root->addStretch(1);

    connect(m_checkUpdatesBtn, &QPushButton::clicked, this, &SettingsDialog::checkForUpdates);
    connect(m_updateDownloadBtn, &QPushButton::clicked, this, [this] {
        if (!m_updateUrl.isEmpty())
            QDesktopServices::openUrl(QUrl(m_updateUrl));
    });
    return page;
}

void SettingsDialog::applyDownloadDir() {
    if (m_downloadDir->text() == m_appliedDownloadDir)
        return;
    m_appliedDownloadDir = m_downloadDir->text();
    const QByteArray dir = m_appliedDownloadDir.toUtf8();
    DZSetDownloadDir(const_cast<char *>(dir.constData()));
}

// Only when something differs: DZSetControlConfig restarts the control server,
// which kills an active Phone Remote session and persists the control API as
// enabled. The token field also reports that its editing is over when nothing changed.
void SettingsDialog::applyControlConfig() {
    const bool enabled = m_ctrlEnable->isChecked();
    if (enabled == m_appliedCtrlEnable && m_ctrlLan->isChecked() == m_appliedCtrlLan &&
        m_ctrlToken->text() == m_appliedCtrlToken)
        return;
    const QByteArray addr  = m_ctrlLan->isChecked() ? QByteArray(":7654") : QByteArray();
    const QByteArray token = m_ctrlToken->text().toUtf8();
    DZSetControlConfig(enabled ? 1 : 0,
                        const_cast<char *>(addr.constData()),
                        const_cast<char *>(token.constData()));
    m_appliedCtrlEnable = enabled;
    m_appliedCtrlLan    = m_ctrlLan->isChecked();
    m_appliedCtrlToken  = m_ctrlToken->text();
    showPhoneRemote(); // the new server has no phone paired
}

void SettingsDialog::showPhoneRemote() {
    const QSignalBlocker quiet(m_phoneRemote);
    m_phoneRemote->setChecked(QJsonDocument::fromJson(takeJson(DZWebRemoteInfoJSON()))
                                  .object().value("enabled").toBool());
}

// Push the chosen sleep-timer preset to the engine live: >0 minutes counts
// down (auto fade-out), <0 pauses at the end of the current track, 0 cancels.
void SettingsDialog::applySleepTimer() {
    const int v = m_sleepTimer->currentData().toInt();
    if (v > 0)
        DZSetSleepTimer(v, 0);
    else if (v < 0)
        DZSetSleepTimer(0, 1);
    else
        DZCancelSleepTimer();
}

// One partial EQ update: serialize the given keys and hand them to the engine
// (every DZSetEQJSON key is optional). EQ setters are cheap atomics, so this
// is a direct call like the other live-apply groups.
void SettingsDialog::sendEQ(const QJsonObject &o) {
    const QByteArray js = QJsonDocument(o).toJson(QJsonDocument::Compact);
    DZSetEQJSON(const_cast<char *>(js.constData()));
}

// (Re)seed every EQ control from the engine's snapshot — on construction
// (another client may have changed the state) and after a preset pick
// (the preset rewrote all ten gains). m_eqLoading keeps the handlers from
// echoing the seeded values straight back to the engine.
void SettingsDialog::refreshEQ() {
    const QJsonObject eq = QJsonDocument::fromJson(takeJson(DZEQJSON())).object();
    m_eqLoading = true;
    m_eqOn->setChecked(eq.value("enabled").toBool());
    m_eqMono->setChecked(eq.value("mono").toBool());
    m_eqPreamp->setValue(qRound(eq.value("preampDb").toDouble() * 10));
    const QJsonArray gains = eq.value("gainsDb").toArray();
    for (int i = 0; i < kEQBands && i < gains.size(); ++i)
        m_eqSliders[i]->setValue(qRound(gains.at(i).toDouble() * 10));
    // First call also builds the preset list from the core-owned table, plus
    // a trailing "Custom" entry (what the engine reports after a manual edit).
    if (m_eqPreset->count() == 0) {
        const QJsonArray presets = eq.value("presets").toArray();
        for (const QJsonValue &v : presets)
            m_eqPreset->addItem(eqPresetLabel(v.toString()), v.toString());
        m_eqCustomIdx = m_eqPreset->count();
        m_eqPreset->addItem(tr("Custom"), QStringLiteral("custom"));
    }
    const int sel = m_eqPreset->findData(eq.value("preset").toString());
    m_eqPreset->setCurrentIndex(sel < 0 ? m_eqCustomIdx : sel);
    m_eqLoading = false;
}

// Timer-coalesced flush of pending slider edits: one cheap DZSetEQJSON call
// per dirty band (usually just the one being dragged), plus the preamp if it
// moved. Persistence is debounced engine-side — nothing to save here.
void SettingsDialog::flushEQ() {
    for (int i : std::as_const(m_eqDirtyBands))
        sendEQ({{QStringLiteral("band"),
                 QJsonObject{{QStringLiteral("index"), i},
                             {QStringLiteral("gainDb"), m_eqSliders[i]->value() / 10.0}}}});
    m_eqDirtyBands.clear();
    if (m_eqPreampDirty) {
        sendEQ({{QStringLiteral("preampDb"), m_eqPreamp->value() / 10.0}});
        m_eqPreampDirty = false;
    }
}

void SettingsDialog::refreshCacheList() {
    if (!m_cacheList || !m_cacheSummary)
        return;
    const QJsonObject obj = QJsonDocument::fromJson(takeJson(DZCacheJSON())).object();
    if (!m_listener.isEmpty() && takeJson(DZListenerKey()) != m_listener) {
        m_cacheList->clear(); // the next listener's do not belong in this window
        m_cacheSummary->clear();
        m_cacheRemoveBtn->setEnabled(false);
        m_cacheClearBtn->setEnabled(false);
        return;
    }
    const bool enabled = obj.value("enabled").toBool();
    const qint64 bytes = static_cast<qint64>(obj.value("bytes").toDouble());
    const QJsonArray tracks = obj.value("tracks").toArray();
    const QLocale loc;

    m_cacheList->clear();
    if (!enabled) {
        m_cacheSummary->setText(
            tr("Stream cache is off. Set a size above to enable it."));
        auto *empty = new QListWidgetItem(tr("Cache disabled"));
        empty->setFlags(Qt::NoItemFlags);
        m_cacheList->addItem(empty);
        m_cacheRemoveBtn->setEnabled(false);
        m_cacheClearBtn->setEnabled(false);
        return;
    }

    const QString sizeStr = loc.formattedDataSize(bytes);
    if (tracks.isEmpty()) {
        m_cacheSummary->setText(tr("No cached tracks (%1 used)").arg(sizeStr));
        auto *empty = new QListWidgetItem(tr("No cached tracks"));
        empty->setFlags(Qt::NoItemFlags);
        m_cacheList->addItem(empty);
    } else {
        m_cacheSummary->setText(
            tr("%n cached track(s) · %1", "", int(tracks.size())).arg(sizeStr));
        for (const QJsonValue &v : tracks) {
            const QJsonObject o = v.toObject();
            const QString id     = o.value("id").toString();
            const QString title  = o.value("title").toString();
            const QString artist = o.value("artist").toString();
            const QString fmt    = o.value("format").toString();
            const qint64  tb     = static_cast<qint64>(o.value("bytes").toDouble());

            QString label = title.isEmpty() ? tr("Track %1").arg(id) : title;
            if (!artist.isEmpty())
                label += QStringLiteral(" · ") + artist;
            QStringList meta;
            if (!fmt.isEmpty())
                meta << fmt;
            if (tb > 0)
                meta << loc.formattedDataSize(tb);
            if (!meta.isEmpty())
                label += QStringLiteral(" (") + meta.join(QStringLiteral(", ")) + QStringLiteral(")");

            auto *it = new QListWidgetItem(label);
            it->setData(Qt::UserRole, id);
            it->setData(Qt::AccessibleTextRole, label);
            it->setToolTip(label);
            m_cacheList->addItem(it);
        }
    }
    m_cacheRemoveBtn->setEnabled(false);
    m_cacheClearBtn->setEnabled(!tracks.isEmpty() || bytes > 0);
}

void SettingsDialog::removeSelectedCached() {
    if (!m_cacheList)
        return;
    QListWidgetItem *it = m_cacheList->currentItem();
    if (!it)
        return;
    const QString id = it->data(Qt::UserRole).toString();
    if (id.isEmpty())
        return;
    const QByteArray idb = id.toUtf8();
    if (DZCacheRemove(const_cast<char *>(idb.constData()))) {
        refreshCacheList();
        emit cacheChanged();
    }
}

void SettingsDialog::clearCache() {
    if (QMessageBox::question(
            this, tr("Clear offline cache"),
            tr("Delete cached tracks and offline collections for every profile on this computer?"),
            QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
        return;
    if (DZCacheClear()) {
        refreshCacheList();
        emit cacheChanged();
    }
}

// On-demand release check: runs DZCheckUpdateJSON off the GUI thread (it hits
// the network) and shows the result inline. Never downloads or installs
// anything — Download just opens the release page in the browser.
void SettingsDialog::checkForUpdates() {
    m_checkUpdatesBtn->setEnabled(false);
    m_updateDownloadBtn->hide();
    m_updateResult->setText(tr("Checking…"));
    m_updateResult->setToolTip(QString());

    // The dialog is a stack local in MainWindow and may be dismissed (Close /
    // Escape) — and thus destroyed — before this blocking network
    // check returns. Guard the GUI-thread callback with a QPointer and post it
    // through qApp (which always outlives the dialog) so nothing dereferences a
    // freed dialog: not the queued lambda, and not invokeMethod's receiver.
    QPointer<SettingsDialog> self(this);
    QtConcurrent::run([this, self] {
        const QByteArray j = takeJson(DZCheckUpdateJSON());
        QMetaObject::invokeMethod(qApp, [this, self, j] {
            if (!self)
                return;
            m_checkUpdatesBtn->setEnabled(true);
            const QJsonObject o = QJsonDocument::fromJson(j).object();
            const QString latest = o.value("latest").toString();
            if (o.value("hasUpdate").toBool()) {
                m_updateUrl = o.value("url").toString();
                m_updateResult->setText(
                    tr("OpenDeezer %1 is available.").arg(latest));
                m_updateResult->setToolTip(o.value("notes").toString());
                m_updateDownloadBtn->show();
            } else if (!latest.isEmpty()) {
                m_updateResult->setText(tr("You're up to date (%1).").arg(latest));
            } else {
                m_updateResult->setText(
                    tr("Couldn't check for updates — try again later."));
            }
        });
    });
}
