#include "libraryfiles.h"

#include <QCloseEvent>
#include <QDialog>
#include <QDir>
#include <QFile>
#include <QFileDialog>
#include <QFont>
#include <QFrame>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QJsonValue>
#include <QLabel>
#include <QMessageBox>
#include <QMetaObject>
#include <QPointer>
#include <QPushButton>
#include <QScrollArea>
#include <QStandardPaths>
#include <QStringList>
#include <QTimer>
#include <QUuid>
#include <QVBoxLayout>
#include <QtConcurrent>

#include <QApplication>

// The checked-in header does not declare the library calls. Free every
// returned string with DZFree. An export runs only after the save dialog
// has returned a path.
extern "C" {
#include "libdeezercore.h"

char *DZExportLikesForJSON(char *listener, char *path, char *format, char *name);
char *DZExportBackupForJSON(char *listener, char *path);
char *DZImportPreviewJSON(char *path);
char *DZImportStatusJSON(void);
char *DZImportCommitJSON(char *title, long long gen);
char *DZRestorePreviewJSON(char *path);
char *DZRestoreStatusJSON(void);
char *DZRestoreCommitJSON(long long gen);
}

namespace {

struct Doc {
    bool isObject = false;
    QJsonObject obj;
};

QByteArray take(char *s) {
    QByteArray b = QByteArrayLiteral("{\"error\":\"failed\"}");
    if (s && s[0])
        b = QByteArray(s);
    if (s)
        DZFree(s);
    return b;
}

Doc parseDoc(const QByteArray &json) {
    Doc d;
    QJsonParseError err;
    const QJsonDocument doc = QJsonDocument::fromJson(json, &err);
    if (err.error == QJsonParseError::NoError && doc.isObject()) {
        d.isObject = true;
        d.obj = doc.object();
    }
    return d;
}

QString codeOf(const Doc &d) {
    if (!d.isObject)
        return QStringLiteral("failed");
    const QString code = d.obj.value(QStringLiteral("error")).toString();
    return code.isEmpty() ? QStringLiteral("failed") : code;
}

QString cachePath() {
    const QString root = QStandardPaths::writableLocation(QStandardPaths::GenericCacheLocation);
    if (root.isEmpty())
        return {};
    const QString dir = root + QStringLiteral("/opendeezer/impex");
    if (!QDir().mkpath(dir))
        return {};
    return dir + QLatin1Char('/') + QUuid::createUuid().toString(QUuid::WithoutBraces);
}

// Import and restore hand the engine a cache file, then delete it. The
// call reads the file before it returns.
QByteArray openRun(const QString &src, bool restore) {
    const QString cache = cachePath();
    if (cache.isEmpty())
        return QByteArrayLiteral("{\"error\":\"bad_file\"}");
    if (!QFile::copy(src, cache)) {
        QFile::remove(cache);
        return QByteArrayLiteral("{\"error\":\"bad_file\"}");
    }
    QByteArray path = QFile::encodeName(cache);
    char *raw = restore ? DZRestorePreviewJSON(path.data()) : DZImportPreviewJSON(path.data());
    const QByteArray json = take(raw);
    QFile::remove(cache);
    return json;
}

// path is the file the listener chose. A failure leaves that file where it was.
QByteArray exportRun(QByteArray listener, const QString &path, const QString &format) {
    if (path.isEmpty())
        return QByteArrayLiteral("{\"error\":\"bad_file\"}");
    QByteArray p = QFile::encodeName(path);
    if (format.isEmpty())
        return take(DZExportBackupForJSON(listener.data(), p.data()));
    QByteArray f = format.toUtf8();
    QByteArray name;
    return take(DZExportLikesForJSON(listener.data(), p.data(), f.data(), name.data()));
}

} // namespace

LibraryFiles::LibraryFiles(const QByteArray &listener, QWidget *parent) : QGroupBox(parent), m_listener(listener) {
    setTitle(tr("Library files"));

    auto *lay = new QVBoxLayout(this);
    auto addAction = [lay](QPushButton *&btn, const QString &title, const QString &sub) {
        btn = new QPushButton(title);
        btn->setAccessibleName(title);
        btn->setAccessibleDescription(sub);
        auto *hint = new QLabel(sub);
        hint->setWordWrap(true);
        QFont f = hint->font();
        f.setPointSize(qMax(1, f.pointSize() - 1));
        hint->setFont(f);
        lay->addWidget(btn, 0, Qt::AlignLeft);
        lay->addWidget(hint);
    };
    addAction(m_exportBtn, tr("Export liked songs"),
              tr("Save them as CSV, M3U, or JSON"));
    addAction(m_backupBtn, tr("Back up the library"),
              tr("Liked songs and playlists in one file"));
    addAction(m_importBtn, tr("Import a playlist"),
              tr("Preview the file, then save it"));
    addAction(m_restoreBtn, tr("Restore a backup"),
              tr("Preview the file, then write it"));

    m_noteLabel = new QLabel;
    m_noteLabel->setWordWrap(true);
    m_noteLabel->setVisible(false);
    lay->addWidget(m_noteLabel);

    m_poll = new QTimer(this);
    m_poll->setInterval(400);
    connect(m_poll, &QTimer::timeout, this, [this] {
        if (!pollOnce())
            m_poll->stop();
    });
    connect(m_exportBtn, &QPushButton::clicked, this, &LibraryFiles::onExport);
    connect(m_backupBtn, &QPushButton::clicked, this, &LibraryFiles::onBackup);
    connect(m_importBtn, &QPushButton::clicked, this, &LibraryFiles::onImport);
    connect(m_restoreBtn, &QPushButton::clicked, this, &LibraryFiles::onRestore);
}

LibraryFiles::~LibraryFiles() {
    m_dead = true;
    if (m_poll)
        m_poll->stop();
    if (m_preview)
        m_preview->removeEventFilter(this);
}

bool LibraryFiles::eventFilter(QObject *obj, QEvent *ev) {
    if (!m_dead && obj == m_preview && ev->type() == QEvent::Close) {
        if (m_busy) {
            ev->ignore();
            return true;
        }
        dropActive();
    }
    return QGroupBox::eventFilter(obj, ev);
}

QString LibraryFiles::likedName(const QString &format) {
    if (format == QLatin1String("m3u"))
        return QStringLiteral("liked-songs.m3u");
    if (format == QLatin1String("json"))
        return QStringLiteral("liked-songs.json");
    return QStringLiteral("liked-songs.csv");
}

QString LibraryFiles::saveFilter(const QString &format) {
    if (format == QLatin1String("m3u"))
        return QStringLiteral("M3U (*.m3u)");
    if (format == QLatin1String("json"))
        return QStringLiteral("JSON (*.json)");
    return QStringLiteral("CSV (*.csv)");
}

QString LibraryFiles::askFormat() {
    QMessageBox box(window());
    box.setWindowTitle(tr("Export format"));
    box.setText(tr("Save them as CSV, M3U, or JSON"));
    auto *csv = box.addButton(QStringLiteral("CSV"), QMessageBox::AcceptRole);
    auto *m3u = box.addButton(QStringLiteral("M3U"), QMessageBox::AcceptRole);
    auto *json = box.addButton(QStringLiteral("JSON"), QMessageBox::AcceptRole);
    auto *cancel = box.addButton(tr("Cancel"), QMessageBox::RejectRole);
    box.setEscapeButton(cancel);
    box.setDefaultButton(cancel);
    box.exec();
    if (box.clickedButton() == csv)
        return QStringLiteral("csv");
    if (box.clickedButton() == m3u)
        return QStringLiteral("m3u");
    if (box.clickedButton() == json)
        return QStringLiteral("json");
    return {};
}

QString LibraryFiles::sentence(const QString &code) const {
    if (code == QLatin1String("bad_file"))
        return tr("That file could not be read.");
    if (code == QLatin1String("bad_format"))
        return tr("That format is not CSV, M3U, or JSON.");
    if (code == QLatin1String("no_match"))
        return tr("Nothing matched.");
    if (code == QLatin1String("not_ready"))
        return tr("Not logged in.");
    if (code == QLatin1String("profile"))
        return tr("The account changed. Nothing more was written.");
    if (code == QLatin1String("canceled"))
        return tr("Canceled.");
    return tr("That could not be written.");
}

QString LibraryFiles::lineLabel(const QJsonObject &line) const {
    const QString title = line.value(QStringLiteral("title")).toString().trimmed();
    const QString id = line.value(QStringLiteral("id")).toString().trimmed();
    const QString artist = line.value(QStringLiteral("artist")).toString().trimmed();
    const QString album = line.value(QStringLiteral("album")).toString().trimmed();
    const QString name = !title.isEmpty() ? title : (!id.isEmpty() ? id : tr("Unknown"));
    QStringList parts;
    parts << name;
    if (!artist.isEmpty())
        parts << artist;
    if (!album.isEmpty())
        parts << album;
    return parts.join(QStringLiteral(" · "));
}

QString LibraryFiles::listTitle(const QJsonObject &pl) const {
    const QString name = pl.value(QStringLiteral("name")).toString().trimmed();
    const QString shown = name.isEmpty() ? tr("Playlist") : name;
    const int n = pl.value(QStringLiteral("tracks")).toArray().size();
    return tr("%1 (%2)").arg(shown, QString::number(n));
}

QString LibraryFiles::commitTitle() const {
    const Doc d = parseDoc(m_importJson);
    const QString name = d.isObject ? d.obj.value(QStringLiteral("name")).toString().trimmed() : QString();
    return name.isEmpty() ? tr("Playlist") : name;
}

void LibraryFiles::setCode(bool restore, const QString &code) {
    QString &slot = restore ? m_restoreCode : m_importCode;
    slot = code;
}

void LibraryFiles::refreshNote() {
    QString text;
    if (m_busy && m_slot == SlotExport)
        text = tr("Writing…");
    else if (m_reading && ((m_slot == SlotImport && m_importGen == 0) ||
                           (m_slot == SlotRestore && m_restoreGen == 0)))
        text = tr("Reading the file.");
    else
        text = m_note;
    m_noteLabel->setText(text);
    m_noteLabel->setVisible(!text.isEmpty());
}

void LibraryFiles::refreshButtons() {
    const bool on = !m_busy && !m_picking;
    m_exportBtn->setEnabled(on);
    m_backupBtn->setEnabled(on);
    m_importBtn->setEnabled(on);
    m_restoreBtn->setEnabled(on);
    refreshNote();
}

void LibraryFiles::addNote(const QString &text, bool dim) {
    auto *l = new QLabel(text);
    l->setWordWrap(true);
    l->setTextInteractionFlags(Qt::TextSelectableByMouse);
    if (dim) {
        QFont f = l->font();
        f.setPointSize(qMax(1, f.pointSize() - 1));
        l->setFont(f);
    }
    m_bodyLay->addWidget(l);
}

void LibraryFiles::addHeading(const QString &text) {
    auto *l = new QLabel(text);
    l->setWordWrap(true);
    QFont f = l->font();
    f.setBold(true);
    l->setFont(f);
    m_bodyLay->addWidget(l);
}

void LibraryFiles::addLines(const QJsonArray &arr) {
    for (const QJsonValue &v : arr) {
        if (!v.isObject())
            continue;
        auto *l = new QLabel(lineLabel(v.toObject()));
        l->setWordWrap(true);
        l->setTextInteractionFlags(Qt::TextSelectableByMouse);
        QFont f = l->font();
        f.setPointSize(qMax(1, f.pointSize() - 1));
        l->setFont(f);
        m_bodyLay->addWidget(l);
    }
}

void LibraryFiles::refreshPreview() {
    if (m_dead || !m_preview)
        return;
    const bool restore = m_activeRestore;
    const QByteArray raw = restore ? m_restoreJson : m_importJson;
    const QString extra = restore ? m_restoreCode : m_importCode;
    const Doc d = parseDoc(raw);
    const QJsonObject o = d.obj;
    const QString phase = d.isObject ? o.value(QStringLiteral("phase")).toString() : QString();
    const QString err = d.isObject ? o.value(QStringLiteral("error")).toString() : QString();
    const QString name = d.isObject ? o.value(QStringLiteral("name")).toString().trimmed() : QString();
    const qint64 matched = d.isObject ? o.value(QStringLiteral("matched")).toInteger() : 0;
    const qint64 doneN = d.isObject ? o.value(QStringLiteral("done")).toInteger() : 0;
    const qint64 total = d.isObject ? o.value(QStringLiteral("total")).toInteger() : 0;
    const bool ready = phase == QLatin1String("ready");
    const bool failed = phase == QLatin1String("error") && err == QLatin1String("failed");
    const bool done = phase == QLatin1String("done");
    const bool showList = !phase.isEmpty() && phase != QLatin1String("resolve") &&
                          phase != QLatin1String("idle") && phase != QLatin1String("commit");
    QString code;
    if (!extra.isEmpty())
        code = extra;
    else if (!err.isEmpty())
        code = err;
    else if (!restore && ready && matched == 0)
        code = QStringLiteral("no_match");
    const bool canWrite = !m_busy && !m_picking && ready && (restore || matched > 0);
    const bool retry = !m_busy && !m_picking && failed;

    const QString fallback = restore ? tr("Restore a backup") : tr("Import a playlist");
    const QString title = name.isEmpty() ? fallback : name;
    m_title->setText(title);
    m_preview->setWindowTitle(title);
    m_closeBtn->setEnabled(!m_busy);
    m_saveBtn->setText(restore ? tr("Restore") : tr("Save"));
    m_saveBtn->setVisible(canWrite);
    m_saveBtn->setEnabled(canWrite);
    m_saveBtn->setDefault(canWrite);
    m_retryBtn->setVisible(retry && !canWrite);
    m_retryBtn->setEnabled(retry && !canWrite);

    while (QLayoutItem *item = m_bodyLay->takeAt(0)) {
        delete item->widget();
        delete item;
    }
    if (!code.isEmpty() && !done)
        addNote(sentence(code), false);
    if (done) {
        const int nrow = o.value(QStringLiteral("rows")).toArray().size();
        const int nlist = o.value(QStringLiteral("playlists")).toArray().size();
        QString fin;
        if (!restore)
            fin = tr("Saved the playlist.");
        else if (nrow == 0 && nlist == 0)
            fin = tr("Nothing to write.");
        else
            fin = tr("Restored liked songs and playlists.");
        addNote(fin, false);
    } else if (m_reading) {
        addNote(tr("Reading the file."), true);
    } else if (m_busy && (ready || phase == QLatin1String("error") || phase == QLatin1String("commit"))) {
        addNote(tr("Writing…"), true);
    } else if (ready && code.isEmpty()) {
        addNote(tr("Nothing is written until you confirm."), true);
    }
    if (retry) {
        addNote(tr("What was already written stays. Retry continues from the item that failed."),
                true);
    }
    if (!showList && code.isEmpty() && !m_reading) {
        if (total > 0)
            addNote(tr("Matching %1 of %2").arg(doneN).arg(total), true);
        else
            addNote(tr("Reading the file."), true);
    }
    if (showList && d.isObject) {
        if (restore) {
            const QJsonArray rows = o.value(QStringLiteral("rows")).toArray();
            addHeading(tr("Liked songs: %1").arg(int(rows.size())));
            addLines(rows);
            const QJsonArray lists = o.value(QStringLiteral("playlists")).toArray();
            addHeading(tr("Playlists: %1").arg(int(lists.size())));
            for (const QJsonValue &v : lists) {
                if (!v.isObject())
                    continue;
                const QJsonObject pl = v.toObject();
                addHeading(listTitle(pl));
                addLines(pl.value(QStringLiteral("tracks")).toArray());
            }
        } else {
            addHeading(tr("Matched: %1").arg(matched));
            addLines(o.value(QStringLiteral("rows")).toArray());
        }
        const QJsonArray misses = o.value(QStringLiteral("misses")).toArray();
        addHeading(tr("Not matched: %1").arg(int(misses.size())));
        addLines(misses);
    }
}

void LibraryFiles::ensureDialog() {
    if (m_preview)
        return;
    m_preview = new QDialog(this);
    m_preview->setModal(false);
    m_preview->setWindowTitle(tr("Import a playlist"));
    m_preview->resize(420, 520);
    m_preview->installEventFilter(this);

    auto *lay = new QVBoxLayout(m_preview);
    m_title = new QLabel;
    m_title->setWordWrap(true);
    QFont tf = m_title->font();
    tf.setBold(true);
    m_title->setFont(tf);
    lay->addWidget(m_title);

    auto *scroll = new QScrollArea;
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    auto *body = new QWidget;
    m_bodyLay = new QVBoxLayout(body);
    m_bodyLay->setContentsMargins(0, 0, 0, 0);
    scroll->setWidget(body);
    lay->addWidget(scroll, 1);

    m_closeBtn = new QPushButton(tr("Close"));
    m_saveBtn = new QPushButton(tr("Save"));
    m_retryBtn = new QPushButton(tr("Retry"));
    m_closeBtn->setAutoDefault(false);
    m_saveBtn->setAutoDefault(false);
    m_retryBtn->setAutoDefault(false);
    m_saveBtn->setVisible(false);
    m_retryBtn->setVisible(false);
    auto *btns = new QHBoxLayout;
    btns->addWidget(m_closeBtn);
    btns->addStretch(1);
    btns->addWidget(m_retryBtn);
    btns->addWidget(m_saveBtn);
    lay->addLayout(btns);

    connect(m_closeBtn, &QPushButton::clicked, this, [this] {
        if (m_preview)
            m_preview->close();
    });
    connect(m_saveBtn, &QPushButton::clicked, this, &LibraryFiles::confirm);
    connect(m_retryBtn, &QPushButton::clicked, this, &LibraryFiles::confirm);
}

void LibraryFiles::present() {
    if (m_dead)
        return;
    ensureDialog();
    m_previewOpen = true;
    refreshPreview();
    m_preview->show();
    m_preview->raise();
    m_preview->activateWindow();
}

void LibraryFiles::dropActive() {
    if (m_poll)
        m_poll->stop();
    m_previewOpen = false;
    if (m_activeRestore) {
        m_restoreGen = 0;
        m_restoreJson.clear();
        m_restoreCode.clear();
    } else {
        m_importGen = 0;
        m_importJson.clear();
        m_importCode.clear();
    }
}

void LibraryFiles::publishCode(bool restore, bool had, const QString &code) {
    const QString use = code.isEmpty() ? QStringLiteral("failed") : code;
    if (!had) {
        m_note = sentence(use);
        refreshNote();
        return;
    }
    setCode(restore, use);
    m_activeRestore = restore;
    present();
}

void LibraryFiles::applyStart(bool restore, bool had, const QByteArray &json) {
    const Doc d = parseDoc(json);
    const qint64 gen = (d.isObject && d.obj.contains(QStringLiteral("gen")))
                           ? d.obj.value(QStringLiteral("gen")).toInteger()
                           : 0;
    if (!d.isObject || gen <= 0) {
        publishCode(restore, had, d.isObject ? codeOf(d) : QStringLiteral("bad_file"));
        return;
    }
    if (restore) {
        m_restoreGen = gen;
        m_restoreJson.clear();
        m_restoreCode.clear();
    } else {
        m_importGen = gen;
        m_importJson.clear();
        m_importCode.clear();
    }
    m_activeRestore = restore;
    present();
    startPoll();
}

void LibraryFiles::applyCommit(bool restore, qint64 gen, const QByteArray &json) {
    if ((restore ? m_restoreGen : m_importGen) != gen)
        return;
    const Doc d = parseDoc(json);
    if (!d.isObject || !d.obj.contains(QStringLiteral("phase"))) {
        setCode(restore, codeOf(d));
        return;
    }
    if (d.obj.value(QStringLiteral("gen")).toInteger() != gen) {
        setCode(restore, QStringLiteral("not_ready"));
        return;
    }
    if (restore)
        m_restoreJson = json;
    else
        m_importJson = json;
    setCode(restore, d.obj.value(QStringLiteral("error")).toString());
}

bool LibraryFiles::pollOnce() {
    if (m_dead || !m_previewOpen)
        return false;
    const bool restore = m_activeRestore;
    const qint64 gen = restore ? m_restoreGen : m_importGen;
    if (gen == 0)
        return false;
    const QByteArray json = take(restore ? DZRestoreStatusJSON() : DZImportStatusJSON());
    const Doc d = parseDoc(json);
    bool keep = true;
    if (!d.isObject || !d.obj.contains(QStringLiteral("phase"))) {
        setCode(restore, codeOf(d));
        keep = false;
    } else {
        const qint64 stgen = d.obj.value(QStringLiteral("gen")).toInteger();
        const QString phase = d.obj.value(QStringLiteral("phase")).toString();
        if (stgen != gen) {
            if (stgen > 0) {
                setCode(restore, QStringLiteral("not_ready"));
                keep = false;
            }
        } else {
            if (restore)
                m_restoreJson = json;
            else
                m_importJson = json;
            if (phase == QLatin1String("ready") || phase == QLatin1String("error") ||
                phase == QLatin1String("done"))
                keep = false;
        }
    }
    refreshPreview();
    return keep;
}

void LibraryFiles::startPoll() {
    m_poll->stop();
    if (!pollOnce())
        return;
    m_poll->start();
}

void LibraryFiles::beginExport(const QString &path, const QString &format) {
    m_note.clear();
    m_busy = true;
    m_slot = SlotExport;
    refreshButtons();
    if (m_previewOpen)
        refreshPreview();
    QPointer<LibraryFiles> self(this);
    const bool likes = !format.isEmpty();
    QtConcurrent::run([self, listener = m_listener, path, format, likes] {
        const QByteArray json = exportRun(listener, path, format);
        QMetaObject::invokeMethod(
            qApp, [self, json, likes] {
                if (!self)
                    return;
                self->m_busy = false;
                self->m_slot = SlotNone;
                self->finishExport(json, likes);
            },
            Qt::QueuedConnection);
    });
}

void LibraryFiles::finishExport(const QByteArray &json, bool likes) {
    const Doc d = parseDoc(json);
    if (d.isObject && d.obj.value(QStringLiteral("ok")).toBool()) {
        if (likes)
            m_note = tr("Exported %1 liked songs.").arg(d.obj.value(QStringLiteral("count")).toInteger());
        else
            m_note = tr("Backed up liked songs and playlists.");
    } else {
        m_note = sentence(d.isObject ? codeOf(d) : QStringLiteral("failed"));
    }
    refreshButtons();
    if (m_previewOpen)
        refreshPreview();
}

void LibraryFiles::beginOpen(const QString &path, bool restore, bool had) {
    m_note.clear();
    m_busy = true;
    m_reading = true;
    m_slot = restore ? SlotRestore : SlotImport;
    refreshButtons();
    if (m_previewOpen)
        refreshPreview();
    QPointer<LibraryFiles> self(this);
    QtConcurrent::run([self, path, restore, had] {
        const QByteArray json = openRun(path, restore);
        QMetaObject::invokeMethod(
            qApp, [self, json, restore, had] {
                if (!self)
                    return;
                self->m_reading = false;
                self->m_busy = false;
                self->m_slot = SlotNone;
                self->applyStart(restore, had, json);
                self->refreshButtons();
            },
            Qt::QueuedConnection);
    });
}

void LibraryFiles::confirm() {
    if (m_dead || m_busy || m_picking)
        return;
    const bool restore = m_activeRestore;
    const qint64 gen = restore ? m_restoreGen : m_importGen;
    if (gen == 0)
        return;
    const QString title = restore ? QString() : commitTitle();
    m_busy = true;
    m_reading = false;
    m_slot = restore ? SlotRestore : SlotImport;
    refreshButtons();
    refreshPreview();
    QPointer<LibraryFiles> self(this);
    QtConcurrent::run([self, restore, gen, title] {
        QByteArray t = title.toUtf8();
        char *raw = restore ? DZRestoreCommitJSON(static_cast<long long>(gen))
                            : DZImportCommitJSON(t.data(), static_cast<long long>(gen));
        const QByteArray json = take(raw);
        QMetaObject::invokeMethod(
            qApp, [self, json, restore, gen] {
                if (!self)
                    return;
                self->applyCommit(restore, gen, json);
                self->m_busy = false;
                self->m_reading = false;
                self->m_slot = SlotNone;
                self->refreshButtons();
                self->refreshPreview();
            },
            Qt::QueuedConnection);
    });
}

void LibraryFiles::onExport() {
    if (m_busy || m_picking)
        return;
    m_picking = true;
    refreshButtons();
    const QString format = askFormat();
    if (format.isEmpty()) {
        m_picking = false;
        refreshButtons();
        return;
    }
    const QString path = QFileDialog::getSaveFileName(
        window(), tr("Export liked songs"), QDir::home().filePath(likedName(format)), saveFilter(format));
    m_picking = false;
    if (path.isEmpty()) {
        refreshButtons();
        return;
    }
    beginExport(path, format);
}

void LibraryFiles::onBackup() {
    if (m_busy || m_picking)
        return;
    m_picking = true;
    refreshButtons();
    const QString path = QFileDialog::getSaveFileName(
        window(), tr("Back up the library"), QDir::home().filePath(QStringLiteral("library.json")),
        QStringLiteral("JSON (*.json)"));
    m_picking = false;
    if (path.isEmpty()) {
        refreshButtons();
        return;
    }
    beginExport(path, QString());
}

void LibraryFiles::onImport() {
    if (m_busy || m_picking)
        return;
    m_picking = true;
    refreshButtons();
    const QString path = QFileDialog::getOpenFileName(window(), tr("Import a playlist"));
    m_picking = false;
    if (path.isEmpty()) {
        refreshButtons();
        return;
    }
    beginOpen(path, false, m_importGen != 0);
}

void LibraryFiles::onRestore() {
    if (m_busy || m_picking)
        return;
    m_picking = true;
    refreshButtons();
    const QString path = QFileDialog::getOpenFileName(window(), tr("Restore a backup"));
    m_picking = false;
    if (path.isEmpty()) {
        refreshButtons();
        return;
    }
    beginOpen(path, true, m_restoreGen != 0);
}
