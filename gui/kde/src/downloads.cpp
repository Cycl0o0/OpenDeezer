#include "downloads.h"

#include <QCheckBox>
#include <QComboBox>
#include <QDesktopServices>
#include <QFileDialog>
#include <QFormLayout>
#include <QFileInfo>
#include <QFutureWatcher>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QShortcut>
#include <QTableWidget>
#include <QTextDocument>
#include <QUrl>
#include <QVBoxLayout>
#include <QtConcurrent>

extern "C" {
#include "libdeezercore.h"
}

namespace {
QString field(const QJsonObject &o, const char *key) {
    return o.value(key).toString();
}

QLabel *label(QVBoxLayout *layout) {
    auto *text = new QLabel;
    text->setTextFormat(Qt::PlainText);
    text->setWordWrap(true);
    text->setTextInteractionFlags(Qt::TextSelectableByMouse);
    layout->addWidget(text);
    return text;
}

QPushButton *button(QBoxLayout *layout, const QString &title) {
    auto *b = new QPushButton(title);
    b->setAutoDefault(false);
    layout->addWidget(b);
    return b;
}

QJsonObject call(QByteArray owner, QJsonObject cmd) {
    auto bytes = QJsonDocument(cmd).toJson(QJsonDocument::Compact);
    char *raw = DZFileExportsJSON(owner.data(), bytes.data());
    auto reply = QJsonDocument::fromJson(QByteArray(raw)).object();
    if (raw) DZFree(raw);
    return reply;
}
}

Downloads::Downloads(QWidget *parent, QByteArray owner, QString kind, QString id, QString name,
                     int quality, bool high, bool lossless)
    : QDialog(parent), listener(owner) {
    setWindowTitle(tr("Downloads"));
    auto *layout = new QVBoxLayout(this);
    message = label(layout);
    if (kind.isEmpty()) message->setText(name);
    if (!kind.isEmpty()) {
        editor = new QWidget;
        auto *options = new QVBoxLayout(editor);
        options->setContentsMargins(0, 0, 0, 0);
        layout->addWidget(editor);
        form(options, kind, id, name, quality, high, lossless);
    } else {
        resize(710, 440);
        heading = label(layout);
        table = new QTableWidget(0, 3);
        table->verticalHeader()->hide();
        table->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
        table->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
        table->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
        table->setSelectionBehavior(QAbstractItemView::SelectRows);
        table->setSelectionMode(QAbstractItemView::SingleSelection);
        table->setEditTriggers(QAbstractItemView::NoEditTriggers);
        table->setAlternatingRowColors(true);
        layout->addWidget(table);
        auto *nav = new QHBoxLayout;
        layout->addLayout(nav);
        back = button(nav, tr("Back"));
        previous = button(nav, tr("Previous"));
        next = button(nav, tr("Next"));
        nav->addStretch();
        refresh = button(nav, tr("Refresh"));
        auto *actions = new QHBoxLayout;
        layout->addLayout(actions);
        folder = button(actions, tr("Open folder"));
        actions->addStretch();
        cancel = button(actions, tr("Cancel download"));
        retry = button(actions, tr("Retry"));
        remove = button(actions, tr("Dismiss"));
        // A poll can shift jobs between mouse press and release. Bind the
        // press to the displayed job and ignore a click on its replacement.
        connect(table, &QTableWidget::cellPressed, this, [this](int row, int) {
            pressedJob = job.isEmpty() ? table->item(row, 0)->data(Qt::UserRole).toString() : QString();
        });
        connect(table, &QTableWidget::cellClicked, this, [this](int row, int) {
            auto *item = table->item(row, 0);
            if (!writing && loaded && job.isEmpty() && item && !pressedJob.isEmpty() &&
                item->data(Qt::UserRole).toString() == pressedJob)
                page(pressedJob, 0);
        });
        for (auto key : {Qt::Key_Return, Qt::Key_Enter}) {
            auto *activate = new QShortcut(QKeySequence(key), table);
            activate->setContext(Qt::WidgetShortcut);
            connect(activate, &QShortcut::activated, this, [this] {
                auto *item = table->item(table->currentRow(), 0);
                if (!writing && loaded && job.isEmpty() && item)
                    page(item->data(Qt::UserRole).toString(), 0);
            });
        }
        connect(back, &QPushButton::clicked, this, [this] { page({}, 0); });
        connect(previous, &QPushButton::clicked, this, [this] { page(job, offset - 100); });
        connect(next, &QPushButton::clicked, this, [this] { page(job, offset + 100); });
        connect(refresh, &QPushButton::clicked, this, [this] {
            message->clear();
            request();
        });
        connect(folder, &QPushButton::clicked, this, [this] {
            auto path = field(summary, "directory");
            int row = table->currentRow();
            if (row >= 0) {
                auto file = table->item(row, 1)->data(Qt::UserRole).toString();
                if (QDir::isAbsolutePath(file)) path = QFileInfo(file).absolutePath();
            }
            if (QDir::isAbsolutePath(path) && !QDesktopServices::openUrl(QUrl::fromLocalFile(path)))
                message->setText(tr("Could not open the folder."));
        });
        auto bind = [this](QPushButton *b, QString action) {
            connect(b, &QPushButton::clicked, this, [this, action] {
                request({{"action", action}, {"job", job}});
            });
        };
        bind(cancel, "cancel");
        bind(retry, "retry");
        bind(remove, "remove");
    }
    auto *bottom = new QHBoxLayout;
    layout->addLayout(bottom);
    bottom->addStretch();
    connect(button(bottom, tr("Close")), &QPushButton::clicked, this, &QDialog::reject);
    poll.setSingleShot(true);
    connect(&poll, &QTimer::timeout, this, [this] { request(); });
    connect(this, &QDialog::finished, this, [this] {
        ++revision;
        poll.stop();
        if (auto *picker = findChild<QFileDialog *>()) picker->reject();
    });
    request();
}

void Downloads::form(QVBoxLayout *layout, QString kind, QString id, QString name,
                     int quality, bool high, bool lossless) {
    label(layout)->setText(name.isEmpty() ? id : name);
    auto *fields = new QFormLayout;
    layout->addLayout(fields);
    auto *format = new QComboBox;
    format->addItem("MP3 128", 0);
    if (high) format->addItem("MP3 320", 1);
    if (lossless) format->addItem("FLAC", 2);
    format->setCurrentIndex(qMax(0, format->findData(quality)));
    fields->addRow(tr("Quality"), format);

    auto *dest = new QHBoxLayout;
    auto *path = new QLineEdit;
    path->setReadOnly(true);
    char *raw = DZDownloadDir();
    path->setText(QString::fromUtf8(raw));
    if (raw) DZFree(raw);
    dest->addWidget(path);
    auto *choose = button(dest, tr("Choose…"));
    connect(choose, &QPushButton::clicked, this, [this, path] {
        QFileDialog picker(this, tr("Folder"), path->text());
        picker.setFileMode(QFileDialog::Directory);
        picker.setOption(QFileDialog::ShowDirsOnly);
        if (picker.exec() && !picker.selectedFiles().isEmpty())
            path->setText(picker.selectedFiles().first());
    });
    fields->addRow(tr("Folder"), dest);
    auto *layoutChoice = new QComboBox;
    layoutChoice->addItem(tr("One folder"), "");
    layoutChoice->addItem(tr("Artist / Album / Number and title"), "{artist}/{album}/{number} {title}");
    fields->addRow(tr("File layout"), layoutChoice);
    auto *tags = new QCheckBox(tr("Fetch extra tags"));
    auto *lyrics = new QCheckBox(tr("Embed lyrics"));
    auto *replace = new QCheckBox(tr("Replace existing files"));
    layout->addWidget(tags);
    layout->addWidget(lyrics);
    layout->addWidget(replace);
    submit = button(layout, tr("Download"));
    connect(submit, &QPushButton::clicked, this, [=] {
        request({{"action", "enqueue"}, {"kind", kind}, {"id", id},
                 {"quality", format->currentData().toInt()}, {"directory", path->text()},
                 {"pattern", layoutChoice->currentData().toString()}, {"metadata", tags->isChecked()},
                 {"lyrics", lyrics->isChecked()}, {"replace", replace->isChecked()}});
    });
}

void Downloads::controls() {
    if (submit) {
        submit->setEnabled(loaded && !writing);
        return;
    }
    const bool detail = !job.isEmpty();
    const auto state = field(summary, "state");
    back->setVisible(detail);
    back->setEnabled(!writing);
    previous->setVisible(detail && offset > 0);
    next->setVisible(detail && offset + 100 < summary["count"].toInt());
    previous->setEnabled(loaded && !writing);
    next->setEnabled(loaded && !writing);
    folder->setVisible(detail && loaded);
    cancel->setVisible(state == "running" || state == "queued");
    retry->setVisible(state == "failed" || state == "canceled");
    remove->setVisible(state == "failed" || state == "canceled" || state == "completed");
    refresh->setEnabled(!writing);
    for (auto *b : {cancel, retry, remove}) b->setEnabled(!writing && !scope.isEmpty());
}

void Downloads::page(QString target, int start) {
    if (writing) return;
    pressedJob.clear();
    job = target;
    offset = start;
    loaded = false;
    summary = {};
    table->setRowCount(0);
    heading->clear();
    request();
}

// A read is only valid for the page that issued it. Writes supersede polls
// immediately, even when the queue is still busy collecting track data.
void Downloads::request(QJsonObject command) {
    if (writing) return;
    poll.stop();
    writing = !command.isEmpty();
    if (writing) {
        message->clear();
        if (submit) editor->setEnabled(false);
    } else {
        command = {{"action", job.isEmpty() ? "list" : "rows"}, {"job", job}, {"offset", offset}};
        if (!loaded && message->text().isEmpty()) message->setText(tr("Loading…"));
    }
    command["scope"] = scope;
    controls();
    int stamp = ++revision;
    auto *watch = new QFutureWatcher<QJsonObject>(this);
    connect(watch, &QFutureWatcherBase::finished, this, [this, watch, stamp, command] {
        auto result = watch->result();
        watch->deleteLater();
        if (stamp != revision) return;
        const QString code = field(result, "status");
        if (code == "listener" || (!scope.isEmpty() && result.contains("scope") &&
                                   field(result, "scope") != scope)) {
            reject();
            return;
        }
        const bool ok = code == "ok" && !field(result, "scope").isEmpty();
        if (writing) {
            writing = false;
            if (submit) {
                if (ok || code.isEmpty()) {
                    uncertain = !ok;
                    accept();
                    return;
                }
                editor->setEnabled(true);
                message->setText(code == "full" ? tr("Queue full. Dismiss finished downloads.")
                                                : tr("Could not start the download."));
                controls();
                return;
            }
            if (!ok) message->setText(tr("Check the queue before trying again."));
            page(field(command, "action") == "remove" || !ok ? QString() : job, 0);
            return;
        }
        if (!ok) {
            if (submit) {
                message->setText(tr("Could not read downloads."));
                return;
            }
            if ((code == "changed" || code == "invalid") && !job.isEmpty()) {
                page({}, 0);
                return;
            }
            message->setText(tr("Could not read downloads."));
            controls();
            return;
        }
        scope = field(result, "scope");
        if (message->text() == tr("Loading…") || message->text() == tr("Could not read downloads."))
            message->clear();
        loaded = true;
        if (!submit) render(result);
        controls();
    });
    watch->setFuture(QtConcurrent::run(call, listener, command));
}

QString Downloads::status(const QJsonObject &item) const {
    auto state = field(item, "state");
    auto code = field(item, "code");
    if (state == "completed") return tr("Saved");
    if (state == "queued") return tr("Queued");
    if (state == "running") return tr("Downloading…");
    if (state == "canceled") return tr("Canceled");
    if (code == "permission") return tr("Access denied");
    if (code == "preview") return tr("Preview only");
    if (code == "premium") return tr("Paid plan required");
    return tr("Failed");
}

void Downloads::render(const QJsonObject &result) {
    const auto jobs = result["jobs"].toArray();
    const bool detail = !job.isEmpty();
    const auto items = detail ? result["rows"].toArray() : jobs;
    if (detail) {
        summary = jobs.first().toObject();
        if (field(summary, "job") != job) {
            page({}, 0);
            return;
        }
        heading->setText(field(summary, "directory") + "\n" + status(summary) + " · " +
                         tr("%1 of %2 saved · %3 failed").arg(summary["completed"].toInt())
                             .arg(summary["count"].toInt()).arg(summary["failed"].toInt()));
    } else {
        heading->setText(jobs.isEmpty() ? tr("No downloads") : tr("Select a download to see its songs."));
    }
    table->setHorizontalHeaderLabels({"#", detail ? tr("Song") : tr("Download"), tr("Progress")});
    // QTableWidget keeps the current row number when a poll removes a
    // preceding job. Keep keyboard activation bound to the same job instead.
    auto *current = detail ? nullptr : table->item(table->currentRow(), 0);
    const QString selected = current ? current->data(Qt::UserRole).toString() : QString();
    const int column = table->currentColumn();
    int selectedRow = -1;
    table->setRowCount(items.size());
    for (int i = 0; i < items.size(); ++i) {
        auto row = items.at(i).toObject();
        auto title = field(row, "title");
        auto progress = status(row);
        if (detail) {
            if (title.isEmpty()) title = field(row, "id");
            auto bytes = row["bytes"].toInteger(), total = row["total"].toInteger();
            if (bytes > 0) progress += " · " + QLocale().formattedDataSize(bytes);
            if (bytes > 0 && total > 0) progress += " / " + QLocale().formattedDataSize(total);
        } else {
            if (!selected.isEmpty() && field(row, "job") == selected) selectedRow = i;
            auto kind = field(row, "kind");
            title = (kind == "album" ? tr("Album") : kind == "playlist" ? tr("Playlist") : tr("Song"))
                    + " " + field(row, "id") + " · " + field(row, "directory");
            progress += QString(" · %1/%2").arg(row["completed"].toInt()).arg(row["count"].toInt());
        }
        QStringList cells = {detail ? QString::number(row["index"].toInt()) : field(row, "job"),
                             title, progress};
        for (int col = 0; col < 3; ++col) {
            auto *cell = table->item(i, col);
            if (!cell) {
                cell = new QTableWidgetItem;
                table->setItem(i, col, cell);
            }
            cell->setText(cells[col]);
            if (col == 0) cell->setData(Qt::UserRole, field(row, "job"));
            if (col == 1) {
                cell->setData(Qt::UserRole, field(row, "path"));
                cell->setToolTip(Qt::convertFromPlainText(title + "\n" + field(row, "path")));
            }
        }
    }
    if (!selected.isEmpty() && (selectedRow < 0 || selectedRow != table->currentRow()))
        table->setCurrentCell(selectedRow, column);
    for (auto value : jobs) {
        auto state = field(value.toObject(), "state");
        if (state == "queued" || state == "running") poll.start(1000);
    }
}
