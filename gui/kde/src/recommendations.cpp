#include "recommendations.h"

#include <QApplication>
#include <QComboBox>
#include <QFutureWatcher>
#include <QJsonDocument>
#include <QLabel>
#include <QListWidget>
#include <QPlainTextEdit>
#include <QPointer>
#include <QPushButton>
#include <QStackedWidget>
#include <QStyle>
#include <QThreadPool>
#include <QTimer>
#include <QVBoxLayout>
#include <QtConcurrent>

extern "C" {
#include "libdeezercore.h"
}

namespace {
// The engine has one review page. A late open from a dismissed window must
// never overtake the next window's first read. Mix playback stays independent.
QThreadPool *reviewPool() {
    static QThreadPool pool;
    static const auto configured = [] { pool.setMaxThreadCount(1); return true; }();
    Q_UNUSED(configured)
    return &pool;
}

QByteArray take(char *s) {
    QByteArray data(s);
    if (s) DZFree(s);
    return data;
}

QJsonObject request(QByteArray owner, const QJsonObject &cmd) {
    if (owner.isEmpty() || take(DZListenerKey()) != owner) return {{"status", "listener"}};
    auto data = QJsonDocument(cmd).toJson(QJsonDocument::Compact);
    return QJsonDocument::fromJson(take(DZRecommendationsJSON(owner.data(), data.data()))).object();
}

void releaseHandle(const QByteArray &owner, const QString &tab, const QString &handle) {
    if (handle.isEmpty()) return;
    (void)QtConcurrent::run(reviewPool(), [owner, tab, handle] {
        request(owner, {{"action", "close"}, {"tab", tab}, {"handle", handle}});
    });
}

QString label(const QJsonObject &row) {
    QStringList fields;
    for (auto key : {"name", "artist", "album", "favoritedAt", "bannedAt"}) {
        const auto text = row.value(key).toString();
        if (!text.isEmpty()) fields << text;
    }
    return fields.join(" · ");
}
}

Recommendations::Recommendations(QByteArray listener, std::function<bool()> valid, QWidget *parent)
    : QDialog(parent), owner(std::move(listener)), current(std::move(valid)) {
    setWindowTitle(tr("Tune my recommendations"));
    resize(610, 470);
    auto *layout = new QVBoxLayout(this);
    tabs = new QComboBox;
    tabs->addItem(tr("Included artists"), "includedArtists");
    tabs->addItem(tr("Excluded artists"), "excludedArtists");
    tabs->addItem(tr("Excluded tracks"), "excludedTracks");
    tabs->setAccessibleName(windowTitle());
    layout->addWidget(tabs);
    status = new QLabel;
    status->setTextFormat(Qt::PlainText);
    status->setWordWrap(true);
    layout->addWidget(status);

    pages = new QStackedWidget;
    layout->addWidget(pages, 1);
    auto *browse = new QWidget;
    auto *body = new QVBoxLayout(browse);
    body->setContentsMargins(0, 0, 0, 0);
    list = new QListWidget;
    list->setWordWrap(true);
    list->setTextElideMode(Qt::ElideNone);
    list->setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
    body->addWidget(list, 1);
    change = new QPushButton;
    body->addWidget(change, 0, Qt::AlignLeading);
    auto *buttons = new QHBoxLayout;
    refresh = new QPushButton(style()->standardIcon(QStyle::SP_BrowserReload), QString());
    refresh->setAccessibleName(tr("Refresh"));
    refresh->setToolTip(tr("Refresh"));
    next = new QPushButton(tr("Next"));
    auto *close = new QPushButton(tr("Close"));
    buttons->addWidget(refresh);
    buttons->addWidget(next);
    buttons->addStretch();
    buttons->addWidget(close);
    body->addLayout(buttons);
    pages->addWidget(browse);

    auto *check = new QWidget;
    auto *form = new QVBoxLayout(check);
    form->setContentsMargins(0, 0, 0, 0);
    question = new QLabel;
    question->setTextFormat(Qt::PlainText);
    question->setWordWrap(true);
    form->addWidget(question);
    details = new QPlainTextEdit;
    details->setReadOnly(true);
    details->setTabChangesFocus(true);
    details->setAccessibleName(windowTitle());
    form->addWidget(details, 1);
    back = new QPushButton(tr("Cancel"));
    approve = new QPushButton;
    form->addWidget(back, 0, Qt::AlignTrailing);
    form->addWidget(approve, 0, Qt::AlignTrailing);
    pages->addWidget(check);
    for (auto *button : {change, refresh, next, close, back, approve}) button->setAutoDefault(false);

    connect(close, &QPushButton::clicked, this, &QDialog::reject);
    connect(refresh, &QPushButton::clicked, this, [this] { load("open"); });
    connect(next, &QPushButton::clicked, this, [this] {
        if (next->isEnabled()) load("next");
    });
    connect(tabs, &QComboBox::currentIndexChanged, this, [this] { load("open"); });
    connect(list, &QListWidget::currentRowChanged, this, &Recommendations::controls);
    connect(list, &QListWidget::itemActivated, this, &Recommendations::review);
    connect(change, &QPushButton::clicked, this, &Recommendations::review);
    connect(back, &QPushButton::clicked, this, &Recommendations::cancel);
    connect(approve, &QPushButton::clicked, this, &Recommendations::confirm);

    auto *guard = new QTimer(this);
    connect(guard, &QTimer::timeout, this, [this] { if (!current()) reject(); });
    guard->start(200);
    load("open");
}

Recommendations::~Recommendations() {
    *active = false;
    release();
}

void Recommendations::done(int result) {
    *active = false;
    release();
    QDialog::done(result);
}

void Recommendations::release() {
    releaseHandle(owner, tab, handle);
    handle.clear();
}

void Recommendations::controls() {
    tabs->setEnabled(!pending && selection < 0);
    refresh->setEnabled(!pending);
    const int index = list->currentRow();
    const auto action = index >= 0 && index < rows.size()
        ? rows.at(index).toObject()["action"].toString() : QString();
    change->setVisible(!pending && !handle.isEmpty() && (action == "ban" || action == "allow"));
    change->setText(action == "ban" ? tr("Block from recommendations…") : tr("Allow in recommendations…"));
}

void Recommendations::load(QString action, QJsonObject fields) {
    if (pending || !*active || !current()) return;
    const bool writing = fields.value("confirmed").toBool();
    if (action == "open") {
        release();
        tab = tabs->currentData().toString();
    } else {
        if (handle.isEmpty() || tab != tabs->currentData().toString()) return;
        fields.insert("handle", handle);
        handle.clear(); // consume before I/O, including double clicks and lost replies
    }
    fields.insert("tab", tab);
    fields.insert("action", action);
    pending = true;
    selection = -1;
    rows = {};
    list->clear();
    details->clear();
    next->hide();
    pages->setCurrentIndex(0);
    controls();
    status->setText(writing ? tr("Saving…") : tr("Loading…"));
    auto *watcher = new QFutureWatcher<QJsonObject>(qApp);
    connect(watcher, &QFutureWatcher<QJsonObject>::finished, watcher,
            [watcher, view = QPointer<Recommendations>(this), key = owner, source = tab, writing] {
        const auto reply = watcher->result();
        watcher->deleteLater();
        if (!view || !*view->active || !view->current() || view->tab != source || view->tabs->currentData().toString() != source ||
            reply["status"] == "listener") {
            releaseHandle(key, source, reply["handle"].toString());
            if (view) view->reject();
            return;
        }
        view->received(reply, writing);
    });
    watcher->setFuture(QtConcurrent::run(reviewPool(), [key = owner, active = active, fields] {
        return *active ? request(key, fields) : QJsonObject();
    }));
}

void Recommendations::received(const QJsonObject &reply, bool writing) {
    pending = false;
    const auto result = reply["status"].toString();
    if (writing) {
        if (result == "ok") {
            load("open");
            status->setText(tr("Recommendation settings saved."));
            return;
        }
        // A missing acknowledgement may mean a committed change. Refresh
        // is always a read, never an automatic retry of this approval.
        status->setText(tr("Change unconfirmed. Check the list again."));
    } else if (result != "ok" || !reply["items"].isArray() || reply["handle"].toString().isEmpty()) {
        status->setText(tr("Could not load recommendations."));
    } else {
        handle = reply["handle"].toString();
        rows = reply["items"].toArray();
        const auto count = reply["estimatedCount"];
        const auto estimate = count.isDouble() ? QStringLiteral("≈%1").arg(count.toInteger()) : QString();
        status->setText(rows.isEmpty() ? tr("None") : estimate);
        list->setAccessibleName(tabs->currentText());
        for (const auto &item : rows) list->addItem(label(item.toObject()));
        if (!rows.isEmpty()) list->setCurrentRow(0);
        next->setVisible(reply["more"].toBool());
    }
    controls();
}

void Recommendations::review() {
    const int i = list->currentRow();
    if (!current() || pending || handle.isEmpty() || selection >= 0 || tab != tabs->currentData().toString() ||
        i < 0 || i >= rows.size()) return;
    const auto row = rows.at(i).toObject();
    const auto action = row["action"].toString();
    if ((action != "allow" && action != "ban") || row["id"].toString().isEmpty()) return;
    selection = i;
    const bool track = tab == "excludedTracks";
    question->setText(action == "ban" ? tr("Block this artist from recommendations?")
                      : track ? tr("Allow this track in recommendations again?")
                              : tr("Allow this artist in recommendations again?"));
    details->setPlainText(tr("Row %1").arg(i + 1) + "\n" + label(row) + "\n" + tr("ID: %1").arg(row["id"].toString()));
    approve->setText(action == "ban" ? tr("Block artist") : track ? tr("Allow track") : tr("Allow artist"));
    pages->setCurrentIndex(1);
    controls();
    back->setDefault(true);
    back->setFocus();
}

void Recommendations::cancel() {
    selection = -1;
    pages->setCurrentIndex(0);
    controls();
    list->setFocus();
}

void Recommendations::confirm() {
    if (selection < 0 || !current() || pending || handle.isEmpty()) return;
    const auto row = rows.at(selection).toObject();
    load(row["action"].toString(), {{"id", row["id"]}, {"confirmed", true}});
}
