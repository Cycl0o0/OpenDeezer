#include "offlineshelf.h"
#include "mainwindow.h"

#include <QDialogButtonBox>
#include <QFutureWatcher>
#include <QHeaderView>
#include <QJsonDocument>
#include <QLabel>
#include <QListWidget>
#include <QLocale>
#include <QMessageBox>
#include <QProgressBar>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QSignalBlocker>
#include <QStackedWidget>
#include <QTableWidget>
#include <QVBoxLayout>
#include <QtConcurrent>

extern "C" {
#include "libdeezercore.h"
}

namespace {
QByteArray take(char *ptr) {
    QByteArray value(ptr);
    if (ptr) DZFree(ptr);
    return value;
}

QJsonObject call(QByteArray owner, QJsonObject cmd) {
    if (owner.isEmpty() || take(DZOfflineListenerKey()) != owner)
        return {};
    auto bytes = QJsonDocument(cmd).toJson(QJsonDocument::Compact);
    const auto reply = take(DZOfflineCollectionsJSON(owner.data(), bytes.data()));
    if (take(DZOfflineListenerKey()) != owner) return {};
    return QJsonDocument::fromJson(reply).object();
}

QString text(const QJsonObject &obj, const char *key) {
    return obj.value(key).toString();
}

qint64 number(const QJsonObject &obj, const char *key) {
    return obj.value(key).toInteger();
}

QString sizeText(qint64 bytes) { return QLocale().formattedDataSize(bytes, 2); }

QString key(const QJsonObject &src) {
    return text(src, "kind") + ":" + text(src, "id");
}

bool attaching(const QString &status) {
    return status == "estimate" || status == "download";
}

bool tooBig(const QJsonObject &result) {
    const auto size = result.value("estimate").toObject();
    return text(result, "status") == "ready" && number(size, "required") > number(size, "available");
}

QJsonObject sourceCommand(const QJsonObject &row, const QString &action) {
    return {{"action", action}, {"kind", text(row, "kind")}, {"id", text(row, "id")},
            {"title", text(row, "title")}, {"cover", text(row, "cover")}};
}

QString title(const QJsonObject &src) {
    return text(src, "kind") == "liked" ? OfflineShelf::tr("Liked Songs") : text(src, "title");
}

} // namespace

OfflineShelf::OfflineShelf(MainWindow &window, const QByteArray &listener)
    : QDialog(&window), w(window), owner(listener), generation(w.m_listenerGen),
      online(w.m_loggedIn), paid(online && w.m_premium) {
    setAttribute(Qt::WA_DeleteOnClose);
    setWindowTitle(tr("Offline collections"));
    resize(860, 565);
    auto *layout = new QVBoxLayout(this);
    summary = new QLabel;
    summary->setTextFormat(Qt::PlainText);
    summary->setWordWrap(true);
    summary->setTextInteractionFlags(Qt::TextSelectableByMouse | Qt::TextSelectableByKeyboard);
    summary->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    layout->addWidget(summary);
    progress = new QProgressBar;
    layout->addWidget(progress);
    auto *approval = new QHBoxLayout;
    save = new QPushButton(tr("Save"));
    cancel = new QPushButton(tr("Cancel"));
    approval->addWidget(save);
    approval->addWidget(cancel);
    omitted = new QPushButton(tr("Skipped tracks"));
    omitted->setCheckable(true);
    approval->addWidget(omitted);
    approval->addStretch();
    layout->addLayout(approval);
    details = new QPlainTextEdit;
    details->setReadOnly(true);
    details->setAccessibleName(omitted->text());
    details->setMaximumHeight(fontMetrics().height() * 5);
    layout->addWidget(details);
    connect(omitted, &QPushButton::toggled, details, &QWidget::setVisible);
    auto *body = new QHBoxLayout;
    library = new QListWidget;
    library->setAccessibleName(windowTitle());
    library->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    library->setTextElideMode(Qt::ElideRight);
    body->addWidget(library, 2);
    songs = new QTableWidget(0, 3);
    songs->setAccessibleName(tr("Songs"));
    songs->setHorizontalHeaderLabels({tr("Song"), tr("Artist"), tr("Size")});
    songs->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    songs->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    songs->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    songs->setSelectionBehavior(QAbstractItemView::SelectRows);
    songs->setSelectionMode(QAbstractItemView::SingleSelection);
    songs->setEditTriggers(QAbstractItemView::NoEditTriggers);
    songs->setWordWrap(false);
    body->addWidget(songs, 3);
    layout->addLayout(body, 1);
    notice = new QLabel;
    notice->setTextFormat(Qt::PlainText);
    notice->setWordWrap(true);
    layout->addWidget(notice);

    auto *actions = new QDialogButtonBox(QDialogButtonBox::Close);
    listen = actions->addButton(tr("Play"), QDialogButtonBox::ActionRole);
    sync = actions->addButton(tr("Refresh"), QDialogButtonBox::ActionRole);
    forget = actions->addButton(tr("Remove"), QDialogButtonBox::ActionRole);
    layout->addWidget(actions);
    for (auto *button : findChildren<QPushButton *>()) button->setAutoDefault(false);
    connect(actions, &QDialogButtonBox::rejected, this, &QDialog::reject);
    connect(library, &QListWidget::currentRowChanged, this, &OfflineShelf::select);
    connect(songs, &QTableWidget::itemSelectionChanged, this, &OfflineShelf::controls);
    connect(songs, &QTableWidget::cellActivated, this, [this](int i, int) { play(i); });
    connect(listen, &QPushButton::clicked, this, [this] { play(songs->currentRow()); });
    connect(sync, &QPushButton::clicked, this, [this] {
        const auto src = lists.at(library->currentRow()).toObject();
        if (!src.isEmpty()) send(sourceCommand(src, "prepare"));
    });
    connect(forget, &QPushButton::clicked, this, &OfflineShelf::removeSelected);
    connect(save, &QPushButton::clicked, this, [this] {
        if (save->isEnabled() && text(job, "status") == "ready")
            send({{"action", "start"}, {"job", text(job, "job")}});
    });
    connect(cancel, &QPushButton::clicked, this, [this] {
        if (cancel->isEnabled()) send({{"action", "cancel"}, {"job", text(job, "job")}});
    });
    poll.setSingleShot(true);
    poll.setInterval(600);
    connect(&poll, &QTimer::timeout, this, [this] {
        send({{"action", "status"}, {"job", text(job, "job")}});
    });
    connect(this, &QDialog::finished, this, [this] { poll.stop(); });
    showTransfer();
}

bool OfflineShelf::current() const {
    return isVisible() && generation == w.m_listenerGen && !w.m_profileSwitching &&
        online == w.m_loggedIn && owner == (online ? w.m_listenerKey : w.m_coldOwner);
}

void OfflineShelf::openShelf(const QJsonObject &source) {
    open();
    send(source.isEmpty() ? QJsonObject{{"action", "status"}} : sourceCommand(source, "prepare"));
}

// One in-flight request. No worker captures a widget, and no response can
// address a replacement window, even after a same-profile login.
void OfflineShelf::request(QJsonObject cmd, Reply done) {
    pending = true;
    controls();
    auto *watch = new QFutureWatcher<QJsonObject>(this);
    connect(watch, &QFutureWatcherBase::finished, this, [this, watch, done] {
        const auto result = watch->result();
        watch->deleteLater();
        if (!current()) return;
        pending = false;
        const auto state = text(result, "status");
        if (state.isEmpty() || state == "listener" || state == "disabled") {
            install({});
            fail(state.isEmpty() ? "listener" : state);
            return;
        }
        done(result);
        controls();
    });
    watch->setFuture(QtConcurrent::run([listener = owner, cmd] { return call(listener, cmd); }));
}

void OfflineShelf::send(QJsonObject cmd) {
    if (!current() || pending) return;
    poll.stop();
    const auto action = text(cmd, "action");
    if (action == "prepare" && !paid) return;
    if (action == "start" && (!paid || text(job, "status") != "ready" || tooBig(job))) return;
    if (action == "start" || action == "cancel") {
        if (text(cmd, "job").isEmpty() || text(cmd, "job") != text(job, "job")) return;
    }
    if (action == "prepare") {
        job = {};
        showTransfer();
        notice->setText(tr("Checking download size…"));
    }
    request(cmd, [this, cmd, action](const QJsonObject &result) {
        if (text(result, "status") == "busy" && (action == "prepare" || action == "forget")) {
            // Only a command conflict may reattach. A terminal busy result
            // from a poll must stop. Never show another list's approval here.
            request({{"action", "status"}}, [this, cmd](const QJsonObject &live) {
                const auto src = live.value("source").toObject();
                if (text(src, "kind") != text(cmd, "kind") ||
                    (text(cmd, "kind") != "liked" && key(src) != key(cmd))) {
                    observe({{"status", "busy"}}, true);
                    return;
                }
                observe(live, true);
            });
            return;
        }
        observe(result, !cmd.contains("job"));
    });
}

void OfflineShelf::observe(QJsonObject result, bool first) {
    const auto phase = text(result, "status");
    const auto handle = text(result, "job");
    if ((attaching(phase) || phase == "ready") && handle.isEmpty()) {
        fail("failed");
        return;
    }
    if (tooBig(result)) {
        request({{"action", "cancel"}, {"job", handle}}, [this, result](const QJsonObject &) {
            job = result;
            showTransfer();
            snapshot({});
        });
        return;
    }
    job = result;
    showTransfer();
    // Read status before list. Transfer completion between reads must never
    // leave the last song pending on screen after polling stops.
    if (first || !attaching(phase)) snapshot({});
    else poll.start();
}

void OfflineShelf::snapshot(Reply done) {
    request({{"action", "list"}}, [this, done](const QJsonObject &result) {
        const auto all = result.value("collections");
        if (text(result, "status") != "ok" || !all.isArray()) {
            fail("failed");
            return;
        }
        for (const auto &value : all.toArray()) {
            if (value.toObject().value("listener").toString().toUtf8() != owner) {
                install({});
                fail("listener");
                return;
            }
        }
        install(all.toArray());
        if (done) done(result);
        if (attaching(text(job, "status"))) poll.start();
    });
}

void OfflineShelf::fail(const QString &code) {
    job = {};
    showTransfer();
    notice->setText(message(code));
}

void OfflineShelf::controls() {
    const auto status = text(job, "status");
    const bool ready = status == "ready" && !tooBig(job);
    const bool running = attaching(status);
    save->setVisible(ready);
    save->setEnabled(!pending && paid && ready && job.value("estimate").isObject());
    cancel->setVisible(ready || running);
    cancel->setEnabled(!pending && (ready || running));
    const bool selected = library->currentRow() >= 0;
    sync->setVisible(online && paid);
    sync->setEnabled(selected && paid && !pending && !ready && !running);
    forget->setEnabled(selected && !pending && !ready && !running);
    const auto *cell = songs->item(songs->currentRow(), 0);
    listen->setEnabled(!pending && cell && cell->flags().testFlag(Qt::ItemIsSelectable));
}

QString OfflineShelf::message(const QString &status) const {
    if (status == "estimate") return tr("Checking download size…");
    if (status == "download") return tr("Downloading…");
    if (status == "complete") return tr("Download finished");
    if (status == "cancelled") return tr("Download cancelled");
    if (status == "full") return tr("Not enough cache space");
    if (status == "transfer") return tr("Download interrupted. Refresh to retry.");
    if (status == "size") return tr("Could not verify the download size.");
    if (status == "changed" || status == "stale") return tr("This estimate expired. Check again.");
    if (status == "busy") return tr("Another download is running.");
    if (status == "disabled") return tr("Enable the stream cache in Settings.");
    if (status == "listener") return tr("Sign in to access saved lists");
    if (status == "network" || status == "offline") return tr("No Internet Connection");
    if (status == "unavailable") return tr("Unavailable offline");
    return tr("Download failed. Refresh to retry.");
}

void OfflineShelf::showTransfer() {
    const auto status = text(job, "status");
    QStringList lines;
    QStringList skipped;
    const auto amount = job.value("estimate").toObject();
    const auto part = job.value("progress").toObject();
    const QString label = title(job.value("source").toObject());
    const bool ready = status == "ready";
    if (status != "ok" && status != "idle" && !status.isEmpty()) {
        const auto phase = ready ? tr("Review download") : message(status);
        lines << (label.isEmpty() ? phase : label + " — " + phase);
    }
    if (ready) {
        lines << tr("%1 needed · %2 available").arg(sizeText(number(amount, "required")), sizeText(number(amount, "available")));
        lines << tr("%1 rows · %2 cached · %3 missing").arg(number(amount, "rows"))
            .arg(number(amount, "cached")).arg(number(amount, "missing"));
        if (tooBig(job)) lines << message("full");
    }
    for (const auto &id : amount.value("skipped").toArray()) skipped << id.toString();
    if (!skipped.isEmpty()) lines << tr("Skipped: %1").arg(skipped.size());
    omitted->setVisible(!skipped.isEmpty());
    if (omitted->property("job").toString() != text(job, "job")) {
        omitted->setProperty("job", text(job, "job"));
        omitted->setChecked(false);
    }
    if (!skipped.isEmpty()) {
        QHash<QString, QString> names;
        const auto src = job.value("source").toObject();
        for (const auto &item : lists) {
            const auto saved = item.toObject();
            if (key(saved) != key(src)) continue;
            for (const auto &song : saved.value("tracks").toArray()) {
                const auto t = song.toObject();
                names.insert(text(t, "id"), text(t, "title"));
            }
        }
        for (const auto &song : w.m_tableTracks) names.insert(song.id, song.name);
        for (auto &id : skipped) {
            if (!names.value(id).isEmpty()) id = names.value(id) + " (" + id + ")";
        }
        details->setPlainText(skipped.join("\n"));
    } else {
        details->clear();
    }
    details->setVisible(omitted->isChecked() && !skipped.isEmpty());
    progress->setVisible(attaching(status));
    if (attaching(status)) {
        const int n = part.value("total").toInt();
        progress->setRange(0, n);
        progress->setValue(part.value("completed").toInt());
        if (n > 0) {
            const auto bytes = status == "estimate" ? number(part, "estimated")
                : number(part, "downloaded") + number(part, "inFlight");
            lines << tr("%1 of %2 tracks · %3").arg(progress->value()).arg(n).arg(sizeText(bytes));
        }
    }
    summary->setText(lines.join("\n"));
    summary->setVisible(!lines.isEmpty());
    controls();
}

void OfflineShelf::install(const QJsonArray &incoming) {
    const auto previous = key(lists.at(library->currentRow()).toObject());
    const int cursor = songs->currentRow();
    int selected = 0;
    {
        const QSignalBlocker block(library);
        library->clear();
        lists = incoming;
        for (const auto &entry : lists) {
            const auto list = entry.toObject();
            QSet<QString> counted;
            int ready = 0;
            qint64 bytes = 0;
            const auto tracks = list.value("tracks").toArray();
            for (const auto &row : tracks) {
                const auto t = row.toObject();
                if (number(t, "bytes") <= 0) continue;
                ready++;
                if (!counted.contains(text(t, "id"))) bytes += number(t, "bytes");
                counted.insert(text(t, "id"));
            }
            if (previous == key(list)) selected = library->count();
            auto *item = new QListWidgetItem(title(list) + "\n" +
                tr("%1 of %2 playable").arg(ready).arg(tracks.size()) + " · " + sizeText(bytes), library);
            item->setToolTip(title(list).toHtmlEscaped());
        }
        library->setCurrentRow(lists.isEmpty() ? -1 : selected);
    }
    select(library->currentRow());
    if (previous == key(lists.at(selected).toObject()) && cursor >= 0 && cursor < songs->rowCount())
        songs->setCurrentCell(cursor, 0);
    notice->setText(lists.isEmpty() ? tr("No saved collections") : QString());
    if (w.reloadOfflineIds()) w.refreshOfflineIndicators();
    if (!online) w.refreshOfflineList();
}

void OfflineShelf::select(int row) {
    const auto items = lists.at(row).toObject().value("tracks").toArray();
    const QSignalBlocker block(songs);
    songs->setRowCount(0);
    songs->setRowCount(items.size());
    int first = -1;
    for (int i = 0; i < items.size(); ++i) {
        const auto song = items.at(i).toObject();
        const qint64 size = number(song, "bytes");
        if (size > 0 && first < 0) first = i;
        const QStringList cells{text(song, "title").isEmpty() ? text(song, "id") : text(song, "title"),
                                text(song, "artist"), size > 0 ? sizeText(size) : tr("Pending")};
        for (int col = 0; col < cells.size(); ++col) {
            auto *cell = new QTableWidgetItem(cells.at(col));
            if (size <= 0) cell->setFlags(Qt::ItemIsEnabled);
            songs->setItem(i, col, cell);
        }
    }
    if (first >= 0) songs->setCurrentCell(first, 0);
    controls();
}

void OfflineShelf::removeSelected() {
    const auto src = lists.at(library->currentRow()).toObject();
    if (pending || src.isEmpty() || !current()) return;
    auto *ask = new QMessageBox(QMessageBox::Question, tr("Remove saved list?"),
        title(src) + "\n" + tr("Shared tracks stay available."), QMessageBox::Yes | QMessageBox::No, this);
    ask->setAttribute(Qt::WA_DeleteOnClose);
    ask->setTextFormat(Qt::PlainText);
    ask->setDefaultButton(QMessageBox::No);
    connect(ask, &QDialog::finished, this, [this, src](int result) {
        if (result == QMessageBox::Yes && current() && !pending &&
            src == lists.at(library->currentRow()).toObject()) send(sourceCommand(src, "forget"));
    });
    ask->open();
}

void OfflineShelf::play(int row) {
    if (pending || !current()) return;
    const auto src = lists.at(library->currentRow()).toObject();
    const auto clicked = src.value("tracks").toArray().at(row).toObject();
    if (number(clicked, "bytes") <= 0) return;
    const auto playGen = w.m_playGen;
    const auto version = DZQueueVersion();
    poll.stop();
    // An external cleanup can shorten a body while this screen is open. Check
    // again on the worker, then check the exact occurrence before playing.
    snapshot([this, src, row, playGen, version](const QJsonObject &) {
        const auto fresh = lists.at(library->currentRow()).toObject();
        if (key(src) != key(fresh) || src.value("tracks") != fresh.value("tracks")) {
            notice->setText(tr("Storage changed. Select the track again."));
            return;
        }
        if (!take(DZConnectedDevice()).isEmpty()) {
            notice->setText(tr("Play locally to use saved songs."));
            return;
        }
        if (w.m_playGen != playGen || version != DZQueueVersion()) {
            notice->setText(tr("The queue changed. Check again."));
            return;
        }
        const auto rows = fresh.value("tracks").toArray();
        QVector<Track> queue;
        int cursor = -1;
        for (int i = 0; i < rows.size(); ++i) {
            const auto t = rows.at(i).toObject();
            if (number(t, "bytes") <= 0) continue;
            if (i == row) cursor = queue.size();
            Track song;
            song.id = text(t, "id");
            if (song.id.isEmpty()) return;
            song.name = text(t, "title").isEmpty() ? song.id : text(t, "title");
            song.artistLine = text(t, "artist");
            song.durationMs = number(t, "durationMs");
            queue.append(song);
        }
        if (cursor < 0 || !current()) return;
        w.playFrom(queue, cursor);
        accept();
    });
}
