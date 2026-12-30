#include <QStatusBar>
#include <utility>
#include "flowpage.h"

#include <QComboBox>
#include <QFutureWatcher>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QListWidget>
#include <QMenu>
#include <QMessageBox>
#include <QPushButton>
#include <QTableWidget>
#include <QVBoxLayout>
#include <QtConcurrent>

extern "C" {
#include "libdeezercore.h"
}

namespace {
QByteArray take(char *ptr) {
    QByteArray data(ptr);
    if (ptr) DZFree(ptr);
    return data;
}

QJsonObject call(QByteArray listener, const QJsonObject &command) {
    auto data = QJsonDocument(command).toJson(QJsonDocument::Compact);
    return QJsonDocument::fromJson(take(DZFlowSessionJSON(listener.data(), data.data()))).object();
}

void closeMix(const QByteArray &listener, const QString &handle) {
    if (!handle.isEmpty())
        (void)QtConcurrent::run([listener, handle] {
            call(listener, {{"action", "close"}, {"handle", handle}});
        });
}
}

FlowPage::FlowPage(MainWindow &window) : QWidget(&window), w(window) {
    // The engine has one preview slot. A slow start must finish before a
    // reopened page starts a new preview, even across a listener change.
    previews.setMaxThreadCount(1);
    auto *layout = new QVBoxLayout(this);
    auto *bar = new QHBoxLayout;
    choices = new QComboBox;
    choices->setAccessibleName(tr("Flow mixes"));
    choices->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
    choices->setMinimumContentsLength(8);
    fresh = new QPushButton(tr("New Flow"));
    review = new QPushButton(tr("Flow settings…"));
    bar->addWidget(choices, 1);
    bar->addWidget(fresh);
    bar->addWidget(review);
    layout->addLayout(bar);
    status = new QLabel;
    status->setTextFormat(Qt::PlainText);
    status->setWordWrap(true);
    layout->addWidget(status);
    table = w.makeTrackTable(QStringLiteral("Flow"));
    w.installTrackMenu(table, &rows);
    groups = new QListWidget;
    layout->addWidget(table, 1);
    layout->addWidget(groups, 1);
    feedback = new QPushButton(tr("Recommendations…"));
    reset = new QPushButton(tr("Reset groups…"));
    auto *recommendations = new QPushButton(tr("Tune my recommendations"));
    connect(recommendations, &QPushButton::clicked, this, [this] { w.openRecommendations(&w); });
    layout->addWidget(recommendations, 0, Qt::AlignLeading);
    layout->addWidget(feedback, 0, Qt::AlignLeading);
    layout->addWidget(reset, 0, Qt::AlignLeading);
    connect(fresh, &QPushButton::clicked, this, [this] { browse(); });
    connect(choices, &QComboBox::activated, this, [this](int i) {
        const auto id = choices->itemData(i).toString();
        if (!id.isEmpty()) browse(id);
    });
    connect(review, &QPushButton::clicked, this, [this] {
        settings(groups->isHidden() ? choices->currentData().toString() : QString());
    });
    connect(reset, &QPushButton::clicked, this, [this] {
        confirm({{"action", "reset"}, {"tuner", choices->currentData().toString()}},
                tr("Reset all group changes for this mix?"));
    });
    connect(table, &QTableWidget::cellActivated, this, [this](int row, int) { play(row); });
    connect(table, &QTableWidget::itemSelectionChanged, this, &FlowPage::controls);
    connect(feedback, &QPushButton::clicked, this, [this] {
        const int row = table->currentRow();
        if (row < 0 || row >= rows.size() || pending) return;
        const auto song = rows[row];
        const int stamp = page;
        QMenu menu(this);
        auto *block = menu.addAction(tr("Block from recommendations…"));
        auto *allow = menu.addAction(tr("Allow in recommendations…"));
        const auto selected = menu.exec(feedback->mapToGlobal(feedback->rect().bottomLeft()));
        if (stamp != page || (selected != block && selected != allow)) return;
        const auto question = selected == block ? tr("Block this track from recommendations?")
                                                : tr("Allow this track in recommendations again?");
        confirm({{"action", selected == block ? "ban" : "allow"}, {"track", song.id}},
                question + "\n" + song.name + " — " + song.artistLine);
    });
    dismiss();
}

void FlowPage::controls() {
    const bool ready = !pending && !preview.isEmpty();
    choices->setEnabled(ready && choices->count() > 1);
    fresh->setEnabled(!pending);
    review->setEnabled(ready && !choices->currentData().toString().isEmpty());
    feedback->setEnabled(ready && !table->selectedItems().isEmpty());
    reset->setEnabled(ready);
    status->setVisible(!status->text().isEmpty());
}

void FlowPage::request(QJsonObject command, Reply done) {
    const auto listener = w.m_listenerKey;
    const auto generation = w.m_listenerGen;
    const auto stamp = page;
    const auto action = command["action"].toString();
    const bool creates = action == "start" || action == "tune";
    if (action != "start") command["handle"] = preview;
    pending = true;
    status->setText(MainWindow::tr("Loading…"));
    controls();
    auto *watch = new QFutureWatcher<QJsonObject>(this);
    connect(watch, &QFutureWatcherBase::finished, this, [=, this] {
        const auto reply = watch->result();
        watch->deleteLater();
        if (stamp != page || generation != w.m_listenerGen || listener != w.m_listenerKey ||
            w.m_profileSwitching || !w.m_loggedIn) {
            if (creates || action == "activate") closeMix(listener, reply["handle"].toString());
            return;
        }
        pending = false;
        status->clear();
        done(reply);
        controls();
    });
    watch->setFuture(QtConcurrent::run(creates ? &previews : QThreadPool::globalInstance(),
                                     [listener, command] { return call(listener, command); }));
}

void FlowPage::release(const QString &handle) {
    if (handle != active && handle != preview) closeMix(w.m_listenerKey, handle);
}

void FlowPage::dismiss() {
    ++page;
    if (prompt) prompt->reject();
    pending = activating = false;
    release(std::exchange(preview, QString()));
    rows.clear();
    table->setRowCount(0);
    choices->clear();
    groups->clear();
    groups->hide();
    reset->hide();
    table->show();
    feedback->show();
    review->setText(tr("Flow settings…"));
    status->clear();
    controls();
}

void FlowPage::markRows() {
    for (int i = 0; i < qMin(table->rowCount(), int(rows.size())); ++i)
        w.markRow(table, i, rows[i]);
}

void FlowPage::openPage() {
    if (pending) return;
    if (active.isEmpty() || version != DZQueueVersion()) {
        browse();
        return;
    }
    dismiss();
    preview = active;
    rows = w.m_queue;
    w.fillTrackTable(table, rows);
    table->selectRow(w.m_queueIndex);
    discover(activeTuner);
}

void FlowPage::browse(const QString &tuner) {
    if (pending || w.m_listenerKey.isEmpty() || w.m_profileSwitching || !w.m_loggedIn) return;
    if (tuner.isEmpty()) dismiss();
    else settings({}); // A review and its reset belong to exactly one named mix.
    request(tuner.isEmpty() ? QJsonObject{{"action", "start"}}
                            : QJsonObject{{"action", "tune"}, {"tuner", tuner}},
            [this, tuner](const QJsonObject &reply) {
        const auto handle = reply["handle"].toString();
        const auto tracks = MainWindow::flowRows(QJsonDocument(reply).toJson());
        if (reply["status"] != "ok" || handle.isEmpty() || tracks.isEmpty()) {
            dismiss();
            release(handle);
            status->setText(tr("No mix available"));
            return;
        }
        preview = handle;
        rows = tracks;
        w.fillTrackTable(table, rows);
        if (!tuner.isEmpty()) return;
        discover({});
    });
}

void FlowPage::discover(const QString &selected) {
    choices->addItem(QStringLiteral("Flow"));
    request({{"action", "tuners"}}, [this, selected](const QJsonObject &r) {
        if (r["status"] != "ok" && r["status"] != "partial") return;
        for (const auto &v : r["tuners"].toArray()) {
            const auto o = v.toObject();
            const auto id = o["id"].toString(), name = o["title"].toString();
            if (!id.isEmpty() && !name.isEmpty()) choices->addItem(name, id);
        }
        const int chosen = choices->findData(selected);
        if (chosen > 0) choices->setCurrentIndex(chosen);
    });
}

void FlowPage::settings(const QString &id) {
    groups->clear();
    groups->setVisible(!id.isEmpty());
    table->setVisible(id.isEmpty());
    feedback->setVisible(id.isEmpty());
    reset->hide();
    review->setText(id.isEmpty() ? tr("Flow settings…") : MainWindow::tr("Back"));
    if (id.isEmpty()) return;
    request({{"action", "settings"}, {"tuner", id}}, [this](const QJsonObject &r) {
        if (r["status"] != "ok" || !r["settings"].isObject()) {
            status->setText(tr("Could not load Flow settings."));
            return;
        }
        const auto config = r["settings"].toObject();
        bool edited = false;
        for (const auto key : {"Considered", "Excluded"}) {
            const auto list = config[key].toArray();
            if (list.isEmpty()) continue;
            auto *heading = new QListWidgetItem(QString(key) == "Considered" ? tr("Used by Flow")
                                                                            : tr("Outside this mix"), groups);
            auto font = heading->font();
            font.setBold(true);
            heading->setFont(font);
            heading->setFlags(Qt::NoItemFlags);
            for (const auto &entry : list) {
                const auto group = entry.toObject();
                auto title = group["Title"].toString();
                if (title.isEmpty()) continue;
                if (group["Edited"].toBool()) {
                    edited = true;
                    title += " · " + tr("Edited");
                }
                groups->addItem(title);
            }
        }
        if (!groups->count()) status->setText(tr("This mix has no adjustable groups."));
        reset->setVisible(edited && config["Customizable"].toBool());
    });
}

void FlowPage::confirm(QJsonObject command, const QString &question) {
    if (pending || prompt || preview.isEmpty() || w.m_profileSwitching) return;
    const auto stamp = page;
    QMessageBox box(QMessageBox::Question, QStringLiteral("Flow"), question,
                    QMessageBox::Yes | QMessageBox::No, this);
    box.setTextFormat(Qt::PlainText);
    box.setDefaultButton(QMessageBox::No);
    prompt = &box;
    const int answer = box.exec();
    prompt = nullptr;
    if (answer != QMessageBox::Yes || stamp != page || w.m_profileSwitching) return;
    command["confirmed"] = true;
    const auto id = command["tuner"].toString();
    reset->hide();
    request(command, [this, id](const QJsonObject &r) {
        const auto result = r["status"] == "ok" ? tr("Flow preferences saved.")
                                                : tr("Could not confirm the Flow change.");
        if (!id.isEmpty()) settings(id);
        w.statusBar()->showMessage(result, 6000);
    });
}

// Never reconstruct a queue by appending the delta. Another controller may
// already have replaced even an identical list. Only adopt a stable snapshot.
bool FlowPage::adopt(qint64 expected, const QVector<Track> &prefix, int row) {
    const auto data = take(DZQueueJSON());
    const auto snapshot = QJsonDocument::fromJson(data).object();
    const auto v = snapshot["version"].toInteger(-1);
    const int cursor = snapshot["index"].toInt(-1);
    auto tracks = MainWindow::flowRows(data);
    if (v < 0 || !snapshot["tracks"].isArray() || cursor < -1 || cursor >= tracks.size() ||
        v != DZQueueVersion() || cursor != DZQueueIndex() || !take(DZConnectedDevice()).isEmpty())
        return false;
    bool matches = v == expected && (row < 0 ? tracks.size() > prefix.size()
                                             : cursor == row && tracks.size() == prefix.size());
    for (int i = 0; matches && i < prefix.size(); ++i)
        matches = !prefix[i].id.isEmpty() && prefix[i].id == tracks[i].id;
    w.m_queue = tracks;
    w.m_seenQueueVersion = v;
    w.m_queueIndex = cursor;
    w.refreshQueuePanel();
    return matches;
}

void FlowPage::play(int row) {
    if (pending || groups->isVisible() || row < 0 || row >= rows.size() || preview.isEmpty() || w.m_profileSwitching)
        return;
    if (!take(DZConnectedDevice()).isEmpty()) {
        status->setText(tr("Play Flow on this computer to keep the mix going."));
        controls();
        return;
    }
    ++w.m_mixGen;
    if (preview == active) {
        if (version == DZQueueVersion()) w.queueJumpTo(row);
        else retire();
        return;
    }
    activating = true;
    const auto gesture = w.m_mixGen;
    const auto before = DZQueueVersion();
    request({{"action", "activate"}, {"version", before}, {"index", row}},
            [this, row, gesture](const QJsonObject &r) {
        activating = false;
        const auto installed = r["version"].toInteger(-1);
        if (gesture == w.m_mixGen && r["status"] == "ok" && r["handle"] == preview &&
            adopt(installed, rows, row)) {
            retire();
            active = preview;
            activeTuner = choices->currentData().toString();
            version = installed;
            w.playCurrent();
        } else {
            dismiss();
            status->setText(tr("The queue changed. Open Flow again."));
        }
    });
}

void FlowPage::retire() {
    const auto old = std::exchange(active, QString());
    if (activating || (!old.isEmpty() && preview == old)) dismiss();
    release(old);
    activeTuner.clear();
    refilling = ended = false;
    attempted = -1;
    version = -1;
}

void FlowPage::tick(int state) {
    if (active.isEmpty() || refilling || activating || w.m_profileSwitching) return;
    if (!w.m_castAddr.isEmpty()) {
        retire();
        return;
    }
    if (version != DZQueueVersion()) {
        adopt(-1, {});
        retire();
        return;
    }
    const int cursor = w.m_queueIndex;
    if (state != 2 || w.m_shuffle || w.m_repeat || cursor < 0 || w.m_queue.size() - cursor > 3) {
        attempted = -1;
        return;
    }
    if (ended || attempted == cursor) return;
    attempted = cursor;
    refilling = true;
    const auto listener = w.m_listenerKey;
    const auto generation = w.m_listenerGen;
    const auto handle = active;
    const auto previous = version;
    auto *watch = new QFutureWatcher<QJsonObject>(this);
    connect(watch, &QFutureWatcherBase::finished, this, [=, this] {
        const auto r = watch->result();
        watch->deleteLater();
        if (generation != w.m_listenerGen || listener != w.m_listenerKey || active != handle) return;
        refilling = false;
        if (w.m_profileSwitching || !w.m_loggedIn || !take(DZConnectedDevice()).isEmpty()) {
            retire();
            return;
        }
        const auto result = r["status"].toString();
        if (DZQueueVersion() == previous) {
            if (result == "changed" || result == "listener") {
                retire();
                return;
            }
            ended = result != "paused" && result != "busy";
            return;
        }
        const auto installed = r["version"].toInteger(-1);
        // The engine commits before the worker returns. Reconcile even if
        // the acknowledgement was lost, but continue only on a verified reply.
        const int oldSize = w.m_queue.size();
        if (!adopt(installed, w.m_queue) || result != "ok" || r["handle"] != handle) {
            retire();
            return;
        }
        version = installed;
        attempted = -1;
        if (preview == handle) {
            const int selection = table->currentRow();
            rows = w.m_queue;
            w.fillTrackTable(table, rows);
            if (selection >= 0) table->selectRow(selection);
        }
        if (w.m_queueIndex == oldSize - 1 && DZState() == 2) w.preloadNext();
    });
    watch->setFuture(QtConcurrent::run([listener, handle, previous] {
        return call(listener, {{"action", "next"}, {"handle", handle}, {"version", previous}});
    }));
}
