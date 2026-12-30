// Explore: albums picked by Deezer, genres and radios, a tab each. A genre opens the page
// of the charts, a radio plays like the one of a song.
#include "ask.h"
#include "layout.h"
#include "mainwindow.h"

#include <QDir>
#include <QJsonArray>
#include <QLabel>
#include <QListWidget>
#include <QStackedWidget>
#include <QStatusBar>
#include <QTabWidget>
#include <QToolButton>
#include <QVBoxLayout>

namespace {

const char *const kLists[] = {"albums", "genres", "stations"}; // as in m_exploreGrids

} // namespace

QString shownLanguage() {
    for (const QString &tag : QLocale().uiLanguages()) {
        const QString lang = tag.section(QLatin1Char('-'), 0, 0);
        if (!QDir(QStringLiteral(":/i18n")).entryList({QStringLiteral("opendeezer_%1*").arg(lang)}).isEmpty())
            return lang;
    }
    return QStringLiteral("en");
}

QWidget *MainWindow::buildExplorePage() {
    auto *w = new QWidget;
    auto *v = new QVBoxLayout(w);
    auto *title = new QLabel(tr("Explore"));
    QFont f = title->font();
    f.setPointSize(f.pointSize() + 6);
    f.setBold(true);
    title->setFont(f);
    v->addWidget(title);
    v->addWidget(m_exploreFailed = failedLabel());

    const QString names[] = {tr("Picked by Deezer"), tr("Genres"), tr("Radios")};
    for (int i = 0; i < 3; ++i) {
        m_exploreGrids[i] = coverGrid(names[i], 110);
        connect(m_exploreGrids[i], &QListWidget::itemActivated, this, [this, i](QListWidgetItem *it) {
            const QString id = it->data(Qt::UserRole).toString(), name = it->data(Qt::UserRole + 1).toString();
            if (i == 0)
                openAlbum({id, name, it->data(Qt::UserRole + 2).toString(), {}, {}});
            else if (i == 1)
                openGenre(id, name);
            else
                startStation(id, name);
        });
    }
    installCardMenu(m_exploreGrids[0]);
    m_exploreTabs = listTabs({m_exploreGrids[0], m_exploreGrids[1], m_exploreGrids[2]});
    connect(m_exploreTabs, &QTabWidget::currentChanged, this, &MainWindow::fillExplore);
    v->addWidget(m_exploreTabs, 1);
    return w;
}

// Under the title of a page that got no answer.
QLabel *MainWindow::failedLabel(const QString &text) {
    auto *l = new QLabel(text + QStringLiteral(" · <a href=\"#\">%1</a>").arg(tr("Retry")));
    l->setTextInteractionFlags(Qt::LinksAccessibleByMouse | Qt::LinksAccessibleByKeyboard);
    l->hide();
    connect(l, &QLabel::linkActivated, this, &MainWindow::refreshPage);
    return l;
}

void MainWindow::loadExplore() {
    if (!m_loggedIn)
        return;
    statusBar()->showMessage(tr("Loading…"));
    ask(DZExploreJSON, shownLanguage(), this, [this, listener = m_listenerGen](const QJsonObject &o) {
        if (listener != m_listenerGen)
            return;
        statusBar()->clearMessage();
        m_exploreFailed->setVisible(o.isEmpty() && m_explore.isEmpty());
        if (o.isEmpty() || o == m_explore)
            return; // what is there stays
        m_explore = o;
        for (int i = 0; i < 3; ++i) {
            m_exploreGrids[i]->clear();
            m_exploreTabs->setTabVisible(i, !o.value(QLatin1String(kLists[i])).toArray().isEmpty());
        }
        fillExplore();
    });
}

// A tab is filled, and fetches its pictures, once it is opened.
void MainWindow::fillExplore() {
    const int i = m_exploreTabs->currentIndex();
    if (i < 0 || m_exploreGrids[i]->count())
        return;
    for (const QJsonValue &v : m_explore.value(QLatin1String(kLists[i])).toArray()) {
        const QJsonObject o = v.toObject();
        const QString name = str(o, "name");
        const QString artist = i ? QString() : str(o.value(QLatin1String("artists")).toArray().first().toObject(), "name");
        auto *it = addCard(m_exploreGrids[i], artist.isEmpty() ? name : name + '\n' + artist, str(o, "artworkUrl"));
        it->setData(Qt::UserRole, str(o, "id"));
        it->setData(Qt::UserRole + 1, name);
        it->setData(Qt::UserRole + 2, artist);
        if (i == 0)
            tagCard(it, QStringLiteral("album"), str(o, "id"), name);
    }
}

void MainWindow::openGenre(const QString &id, const QString &name) {
    leavePage();
    showCharts(id, name);
}

// The charts of a genre; without one, those of all music.
void MainWindow::showCharts(const QString &genreId, const QString &name) {
    if (genreId != m_genreId) { // nothing of the other charts under this title
        m_chartsTracks.clear();
        m_chartsTrackTable->setRowCount(0);
        m_chartsResults->clear();
        m_chartsTabs->setCurrentIndex(0);
    }
    m_genreId = genreId;
    m_chartsTitle->setText(name);
    m_chartsBack->setVisible(!genreId.isEmpty());
    m_chartsFailed->hide();
    m_stack->setCurrentIndex(6);
    loadCharts();
}
