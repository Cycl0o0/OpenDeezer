// Home: the sections Deezer puts together for the listener, a row of covers each. They take
// the place of the charts, which come back when Deezer sends none.
#include "ask.h"
#include "layout.h"
#include "mainwindow.h"

#include <QJsonArray>
#include <QLabel>
#include <QListWidget>
#include <QScrollBar>
#include <QVBoxLayout>

namespace {

QListWidget *coverRail(const QString &name) {
    QListWidget *r = coverGrid(name, 110);
    r->setWrapping(false);
    r->setResizeMode(QListView::Fixed);
    r->setVerticalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    r->setFixedHeight(r->gridSize().height() + r->horizontalScrollBar()->sizeHint().height() + 2 * r->frameWidth());
    leaveWheelToPage(r);
    return r;
}

} // namespace

// Asks again once the answer is half an hour old: on the way back from an album the rows
// are as they were.
void MainWindow::loadHomePicks() {
    if (m_homePicksRead.isValid() && !m_homePicksRead.hasExpired(30 * 60 * 1000))
        return;
    m_homePicksRead.start(); // now: Home is shown twice when the app starts
    ask(DZHomeSectionsJSON, shownLanguage(), this, [this, listener = m_listenerGen](const QJsonObject &o) {
        if (outdated(listener))
            return;
        if (o.isEmpty())
            m_homePicksRead.invalidate(); // what is there stays
        else
            showHomePicks(o.value(QLatin1String("sections")).toArray());
        if (!m_homePicksShown.isEmpty())
            m_homeFailed->hide();
        m_homeTracksTitle->setVisible(m_homePicksShown.isEmpty());
        m_homeTracksRail->setVisible(m_homePicksShown.isEmpty());
    });
}

void MainWindow::showHomePicks(const QJsonArray &sections) {
    if (sections == m_homePicksShown)
        return;
    m_homePicksShown = sections;
    qDeleteAll(m_homePicks->findChildren<QWidget *>(QString(), Qt::FindDirectChildrenOnly));
    delete m_homePicks->layout();
    auto *v = new QVBoxLayout(m_homePicks);
    v->setContentsMargins(0, 0, 0, 0);
    v->setSpacing(18);
    for (const QJsonValue &section : sections) {
        const QString name = str(section.toObject(), "title");
        auto *title = new ElidedLabel(name);
        QFont f = title->font();
        f.setPointSize(f.pointSize() + 2);
        f.setBold(true);
        title->setFont(f);
        v->addWidget(title);

        QListWidget *rail = coverRail(name);
        QVector<Track> songs;
        for (const QJsonValue &c : section.toObject().value(QLatin1String("cards")).toArray()) {
            const QString type = str(c.toObject(), "type");
            const QJsonObject o = c.toObject().value(type).toObject();
            QString text = str(o, "name"), under;
            if (type == QLatin1String("track"))
                under = str(o, "artistLine");
            else if (type == QLatin1String("album"))
                under = str(o.value(QLatin1String("artists")).toArray().first().toObject(), "name");
            else if (type == QLatin1String("playlist"))
                under = str(o, "owner");
            auto *it = addCard(rail, under.isEmpty() ? text : text + '\n' + under, str(o, "artworkUrl"));
            it->setData(Qt::UserRole, c.toObject());
            tagCard(it, type, str(o, "id"), text, str(o, "ownerId"));
            if (type == QLatin1String("track") && !c.toObject().value(QLatin1String("mix")).toBool()) {
                it->setData(Qt::UserRole + 1, songs.size());
                songs.push_back(trackOf(o));
            }
        }
        connect(rail, &QListWidget::itemActivated, this, [this, songs](QListWidgetItem *it) {
            if (const QVariant song = it->data(Qt::UserRole + 1); song.isValid())
                playFrom(songs, song.toInt());
            else
                openHomeCard(it->data(Qt::UserRole).toJsonObject());
        });
        installCardMenu(rail);
        v->addWidget(rail);
    }
    m_homePicks->setVisible(!sections.isEmpty());
}

void MainWindow::openHomeCard(const QJsonObject &card) {
    const QString type = str(card, "type");
    const QJsonObject o = card.value(type).toObject();
    const QString id = str(o, "id"), name = str(o, "name"), cover = str(o, "artworkUrl");
    if (type == QLatin1String("track"))
        startTrackRadio(id); // it stands for the mix that starts with this song, not for its row
    else if (type == QLatin1String("album"))
        openAlbum({id, name, str(o.value(QLatin1String("artists")).toArray().first().toObject(), "name"), cover, {}});
    else if (type == QLatin1String("artist"))
        openArtist(id);
    else if (type == QLatin1String("playlist"))
        openPlaylist({id, name, str(o, "owner"), cover, str(o, "ownerId"), o.value(QLatin1String("trackCount")).toInt()});
    else if (type == QLatin1String("podcast"))
        openPodcast({id, name, str(o, "description"), cover, o.value(QLatin1String("episodeCount")).toInt()});
}
