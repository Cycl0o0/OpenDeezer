// Search: results while typing, a tab for each type that goes on while one scrolls, and
// the last searches under the empty field.
#include "ask.h"
#include "layout.h"
#include "mainwindow.h"

#include <QBoxLayout>
#include <QJsonArray>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QPushButton>
#include <QScrollBar>
#include <QStatusBar>
#include <QTabWidget>
#include <QTableWidget>
#include <QTimer>

namespace {
// The tabs: the engine's name for the type, and its list in an answer.
const char *const kKinds[] = {"track", "album", "artist", "playlist", "podcast"};
const char *const kLists[] = {"tracks", "albums", "artists", "playlists", "podcasts"};

bool linkTyped(const QString &text) {
    QByteArray t = text.trimmed().toUtf8();
    return DZLooksLikeLink(t.data());
}
} // namespace

QWidget *MainWindow::buildSearchPage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);

    auto *top = new QHBoxLayout;
    m_searchEdit = new QLineEdit;
    m_searchEdit->setPlaceholderText(tr("Search Deezer…"));
    m_searchEdit->setAccessibleName(tr("Search"));
    m_searchEdit->setClearButtonEnabled(true);
    auto *btn = new QPushButton(tr("Search"));
    top->addWidget(m_searchEdit, 1);
    top->addWidget(btn);
    v->addLayout(top);
    v->addWidget(m_searchFailed = failedLabel());
    v->addWidget(m_searchNothing = new QLabel(tr("Nothing found.")));

    m_recent = new QWidget;
    auto *rv = new QVBoxLayout(m_recent);
    rv->setContentsMargins(0, 0, 0, 0);
    auto *head = new QHBoxLayout;
    auto *title = new QLabel(tr("Recent searches"));
    QFont f = title->font();
    f.setBold(true);
    title->setFont(f);
    head->addWidget(title, 1);
    auto *clear = new QPushButton(tr("Clear recent searches"));
    connect(clear, &QPushButton::clicked, this, [this] {
        DZRecentSearchesClearFor(m_listenerKey.data());
        m_searchEdit->setFocus(); // the button goes
        showSearch();
    });
    head->addWidget(clear);
    rv->addLayout(head);
    m_recentList = new QListWidget;
    m_recentList->setAccessibleName(title->text());
    connect(m_recentList, &QListWidget::itemActivated, this, [this](QListWidgetItem *it) {
        m_searchEdit->setText(it->text());
        m_searchEdit->setFocus();
        runSearch();
    });
    rv->addWidget(m_recentList);
    v->addWidget(m_recent, 1);

    m_searchTrackTable = makeTrackTable(tr("Tracks"));
    connect(m_searchTrackTable, &QTableWidget::cellActivated, this, [this](int row, int) {
        keepSearch();
        playFrom(m_searchTracks, row);
    });
    installTrackMenu(m_searchTrackTable, &m_searchTracks);
    m_searchLists[0] = m_searchTrackTable;
    const QString names[] = {{}, tr("Albums"), tr("Artists"), tr("Playlists"), tr("Podcasts")};
    for (int i = 1; i < kSearchKinds; ++i) {
        QListWidget *grid = coverGrid(names[i], 110);
        m_searchLists[i] = grid;
        connect(grid, &QListWidget::itemActivated, this, [this, i](QListWidgetItem *it) {
            keepSearch();
            const QString id = it->data(Qt::UserRole).toString(), name = it->data(Qt::UserRole + 1).toString();
            const QString by = it->data(Qt::UserRole + 2).toString(), cover = it->data(Qt::UserRole + 3).toString();
            switch (i) {
            case 1: openAlbum({id, name, by, cover, {}}); break;
            case 2: openArtist(id); break;
            case 3: openPlaylist({id, name, by, cover, {}}); break;
            case 4: openPodcast({id, name, {}, cover, 0}); break;
            }
        });
        installCardMenu(grid);
    }
    m_searchTabs = listTabs({m_searchLists[0], m_searchLists[1], m_searchLists[2], m_searchLists[3], m_searchLists[4]});
    v->addWidget(m_searchTabs, 1);
    auto *actions = new QHBoxLayout; // under the lists: they must not move under a double click
    actions->addStretch(1);
    for (int i = 1; i < kSearchKinds; ++i)
        installLibraryAction(static_cast<QListWidget *>(m_searchLists[i]), actions);
    connect(m_searchTabs, &QTabWidget::currentChanged, this, &MainWindow::refreshLibraryActions);
    v->addLayout(actions);
    v->addStretch(); // when none of the lists is there
    for (QAbstractItemView *list : m_searchLists) {
        connect(list->verticalScrollBar(), &QScrollBar::valueChanged, this, &MainWindow::searchOn);
        connect(list->verticalScrollBar(), &QScrollBar::rangeChanged, this, &MainWindow::searchOn);
    }
    connect(m_searchTabs, &QTabWidget::currentChanged, this, &MainWindow::searchOn);

    m_searchPause = new QTimer(this); // a search is five requests, and Deezer allows 50 in 5 s
    m_searchPause->setSingleShot(true);
    m_searchPause->setInterval(300);
    connect(m_searchPause, &QTimer::timeout, this, &MainWindow::runSearch);
    connect(m_searchEdit, &QLineEdit::textChanged, this, [this] {
        ++m_searchGen;
        m_searchPause->start();
        if (m_searchEdit->text().trimmed().isEmpty()) {
            statusBar()->clearMessage(); // nothing is searched any more
            showSearch();
        }
    });
    auto now = [this] {
        if (linkTyped(m_searchEdit->text()))
            return followLink();
        keepSearch();
        if (m_searchEdit->text().trimmed() != m_searched || !m_searchFailed->isHidden())
            runSearch();
    };
    connect(btn, &QPushButton::clicked, this, now);
    connect(m_searchEdit, &QLineEdit::returnPressed, this, now);
    showSearch();
    return w;
}

// The part of the page that the text in the field and the last answer ask for.
void MainWindow::showSearch() {
    const bool none = m_searchEdit->text().trimmed().isEmpty();
    if (none) {
        m_searchPause->stop();
        m_searched.clear();
        m_recentList->clear();
        if (m_loggedIn) {
            char *json = DZRecentSearchesForJSON(m_listenerKey.data());
            for (const QJsonValue &v : QJsonDocument::fromJson(json).object().value(QLatin1String("searches")).toArray())
                m_recentList->addItem(v.toString());
            DZFree(json);
        }
    }
    bool found = false;
    for (int i = 0; i < kSearchKinds; ++i)
        found |= m_searchTabs->isTabVisible(i);
    const bool answered = !none && !m_searched.isEmpty();
    m_recent->setVisible(none && m_recentList->count());
    m_searchFailed->setVisible(answered && m_searchError);
    m_searchNothing->setVisible(answered && !m_searchError && !found);
    m_searchTabs->setVisible(answered && !m_searchError && found);
}

// Return, or opening a result: this is what one was looking for.
void MainWindow::keepSearch() {
    QByteArray q = m_searchEdit->text().trimmed().toUtf8();
    if (!q.isEmpty() && !linkTyped(q))
        DZRecentSearchAddFor(m_listenerKey.data(), q.data());
}

// The results on screen stay until the new ones are here.
void MainWindow::runSearch() {
    const QString q = m_searchEdit->text().trimmed();
    m_searchPause->stop();
    if (!m_loggedIn || q.isEmpty() || linkTyped(q))
        return;
    statusBar()->showMessage(tr("Searching…"));
    ask(DZSearchJSON, q, this, [this, q, want = ++m_searchGen](const QJsonObject &o) {
        if (want != m_searchGen)
            return; // the text has changed since
        ++m_searchGen; // more of the results that go now may still be on its way
        statusBar()->clearMessage();
        m_searched    = q;
        m_searchError = o.isEmpty();
        m_searchNext  = o.value(QLatin1String("next")).toObject();
        m_searchIds.clear();
        const QWidget *shown = m_searchTabs->currentWidget();
        int first = -1;
        for (int i = 0; i < kSearchKinds; ++i) {
            addFound(i, o, true);
            const bool any = m_searchLists[i]->model()->rowCount() > 0;
            m_searchTabs->setTabVisible(i, any);
            if (any && (first < 0 || m_searchLists[i] == shown))
                first = i; // the type one was looking at, else the first there is
        }
        m_searchTabs->setCurrentIndex(qMax(0, first));
        showSearch();
    });
}

// Return on a Deezer link opens it. Other text, or another page, drops the answer.
void MainWindow::followLink() {
    if (!m_loggedIn)
        return;
    m_searchPause->stop();
    statusBar()->showMessage(tr("Loading…"));
    ask(DZResolveLinkJSON, m_searchEdit->text().trimmed(), this,
        [this, list = ++m_listGen, text = m_searchGen](const QJsonObject &o) {
            if (list != m_listGen || text != m_searchGen)
                return;
            statusBar()->clearMessage();
            if (!openResolvedLink(str(o, "kind"), str(o, "id")))
                statusBar()->showMessage(tr("That link could not be opened"), 4000);
        });
}

// Puts the results of one type into its tab, after those it has. Deezer's pages overlap.
void MainWindow::addFound(int kind, const QJsonObject &answer, bool fresh) {
    QJsonArray more;
    for (const QJsonValue &v : answer.value(QLatin1String(kLists[kind])).toArray()) {
        const QString key = QLatin1String(kKinds[kind]) + str(v.toObject(), "id");
        if (!m_searchIds.contains(key))
            more.append(v);
        m_searchIds.insert(key);
    }
    if (kind == 0)
        return addFoundTracks(more, fresh);
    auto *grid = static_cast<QListWidget *>(m_searchLists[kind]);
    if (fresh)
        grid->clear();
    for (const QJsonValue &v : std::as_const(more)) {
        const QJsonObject o = v.toObject();
        const QString name = str(o, "name");
        const QString by = kind == 1 ? str(o.value(QLatin1String("artists")).toArray().first().toObject(), "name")
                         : kind == 3 ? str(o, "owner") : QString();
        auto *it = addCard(grid, by.isEmpty() ? name : name + '\n' + by, str(o, "artworkUrl"));
        it->setData(Qt::UserRole, str(o, "id"));
        it->setData(Qt::UserRole + 1, name);
        it->setData(Qt::UserRole + 2, by);
        it->setData(Qt::UserRole + 3, str(o, "artworkUrl"));
        tagCard(it, QLatin1String(kKinds[kind]), str(o, "id"), name, str(o, "ownerId"));
    }
}

// Near the end of the open tab: its next results. It is called again when they have come,
// because a page can be short or bring only what is there already.
void MainWindow::searchOn() {
    const int kind = m_searchTabs->currentIndex();
    if (kind < 0 || m_searchMore || !m_searchTabs->isVisible())
        return;
    const QScrollBar *bar = m_searchLists[kind]->verticalScrollBar();
    const QJsonValue from = m_searchNext.value(QLatin1String(kKinds[kind]));
    if (from.isUndefined() || bar->value() < bar->maximum() - bar->pageStep())
        return;
    m_searchMore = true;
    statusBar()->showMessage(tr("Loading…"));
    auto call = [kind, index = from.toInt()](char *q) { return DZSearchMoreJSON(q, const_cast<char *>(kKinds[kind]), index); };
    ask(call, m_searched, this, [this, kind, want = m_searchGen](const QJsonObject &o) {
        m_searchMore = false;
        if (want != m_searchGen)
            return searchOn(); // for the results that are here now
        if (o.isEmpty()) { // scrolling asks again
            statusBar()->showMessage(tr("Couldn't load results"), 5000);
            return;
        }
        statusBar()->clearMessage();
        const QString key = QLatin1String(kKinds[kind]);
        const QJsonValue next = o.value(QLatin1String("next")).toObject().value(key);
        if (next.isUndefined())
            m_searchNext.remove(key);
        else
            m_searchNext.insert(key, next);
        addFound(kind, o, false);
        QTimer::singleShot(0, this, &MainWindow::searchOn);
    });
}
