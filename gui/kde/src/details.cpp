#include "details.h"
#include "ask.h"
#include "mainwindow.h"

#include <QDate>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QJsonArray>
#include <QListWidget>
#include <QLocale>
#include <QMenu>
#include <QStackedWidget>
#include <QStatusBar>
#include <QTabWidget>
#include <QVBoxLayout>

namespace {

QStringList names(const QJsonValue &list) {
    QStringList all;
    for (const QJsonValue &v : list.toArray())
        all << (v.isObject() ? str(v.toObject(), "name") : v.toString());
    return all;
}

// "2001-03-07" the way the listener writes dates.
QString longDate(const QString &day) {
    const QDate d = QDate::fromString(day, Qt::ISODate);
    //: The format of a date such as "March 7, 2001", for QLocale::toString()
    return d.isValid() ? QLocale().toString(d, AlbumLine::tr("MMMM d, yyyy")) : day;
}

// A label for what Deezer tells. QLabel follows the direction of its text: in Arabic, a
// name in Latin letters would stand at the far end of the window.
QLabel *value(const QString &text) {
    auto *l = new QLabel(text);
    l->setWordWrap(true);
    l->setAlignment((QApplication::isRightToLeft() ? Qt::AlignRight : Qt::AlignLeft) | Qt::AlignAbsolute | Qt::AlignVCenter);
    return l;
}

const char *const kTypes[] = {"album", "ep", "single", "compile"}; // as in m_releases

} // namespace

// ---- under the title of an album ------------------------------------------

void AlbumLine::showAlbum(const QString &id) {
    setVisible(!id.isEmpty());
    if (id != m_id)
        setText(QStringLiteral(" ")); // keeps its place, so that nothing moves later
    m_id = id;
    if (id.isEmpty())
        return;
    ask(DZAlbumDetailsJSON, id, this, [this, id](const QJsonObject &o) {
        if (id != m_id || o.isEmpty())
            return;
        const QString type = str(o, "type");
        QStringList facts{type == QLatin1String("ep")        ? tr("EP")
                          : type == QLatin1String("single")  ? tr("Single")
                          : type == QLatin1String("compile") ? tr("Compilation")
                                                             : tr("Album")};
        if (!str(o, "releaseDate").isEmpty())
            facts << longDate(str(o, "releaseDate"));
        if (const int n = o.value(QLatin1String("trackCount")).toInt())
            facts << tr("%n track(s)", "", n);
        const int min = int(o.value(QLatin1String("durationMs")).toDouble() / 60000);
        if (min >= 60)
            facts << tr("%1 h %2 min").arg(min / 60).arg(min % 60);
        else if (min > 0)
            facts << tr("%1 min").arg(min);
        facts << names(o.value(QLatin1String("genres"))).join(QStringLiteral(", ")) << str(o, "label");
        facts.removeAll(QString());
        setText(facts.join(QStringLiteral(" · ")));
        emit artistKnown(names(o.value(QLatin1String("artists"))).value(0));
    });
}

// ---- a song ---------------------------------------------------------------

SongDetails::SongDetails(const QString &id, const QString &title, QWidget *parent) : QDialog(parent) {
    setAttribute(Qt::WA_DeleteOnClose);
    setWindowTitle(tr("Song Details"));
    setMinimumWidth(380);

    auto *v = new QVBoxLayout(this);
    auto *name = value(title);
    name->setTextFormat(Qt::PlainText);
    QFont f = name->font();
    f.setBold(true);
    name->setFont(f);
    v->addWidget(name);
    m_form = new QFormLayout;
    auto *state = new QLabel(tr("Loading…"));
    m_form->addRow(state);
    v->addLayout(m_form);
    v->addStretch(1);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close);
    connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
    v->addWidget(buttons);

    ask(DZTrackDetailsJSON, id, this, [this, state](const QJsonObject &o) {
        if (o.isEmpty()) {
            state->setText(tr("Couldn't load the details"));
            return;
        }
        m_form->removeRow(state);
        fill(o);
    });
}

void SongDetails::fill(const QJsonObject &song) {
    const QString album = str(song, "albumId"), albumName = str(song, "albumName");
    if (!album.isEmpty())
        addLink(tr("Album"), albumName, [this, album, albumName] { emit albumChosen(album, albumName); });
    for (const QJsonValue &v : song.value(QLatin1String("artists")).toArray()) {
        const QString id = str(v.toObject(), "id");
        if (!id.isEmpty() && id != QLatin1String("0"))
            addLink(tr("Artist"), str(v.toObject(), "name"), [this, id] { emit artistChosen(id); });
    }
    if (!str(song, "releaseDate").isEmpty())
        addText(tr("Release date"), longDate(str(song, "releaseDate")));
    const int track = song.value(QLatin1String("trackNumber")).toInt();
    const int disc  = song.value(QLatin1String("discNumber")).toInt();
    if (track > 0)
        addText(tr("Track number"), disc > 1 ? QStringLiteral("%1-%2").arg(disc).arg(track) : QString::number(track));

    const QHash<QString, QString> roles{{"composer", tr("Composer")}, {"author", tr("Lyricist")},
                                        {"producer", tr("Producer")}, {"vocals", tr("Lead vocals")},
                                        {"mixing", tr("Mixing")},     {"mastering", tr("Mastering")}};
    for (const QJsonValue &v : song.value(QLatin1String("credits")).toArray()) {
        const QString role = str(v.toObject(), "role");
        addText(roles.value(role, role), names(v.toObject().value(QLatin1String("names"))).join(QStringLiteral(", ")));
    }
}

void SongDetails::addText(const QString &label, const QString &text) {
    auto *l = value(text);
    l->setTextFormat(Qt::PlainText);
    l->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_form->addRow(tr("%1:").arg(label), l);
}

// The page opens under this window, which goes.
void SongDetails::addLink(const QString &label, const QString &text, std::function<void()> open) {
    auto *l = value(QStringLiteral("<a href=\"#\">%1</a>").arg(text.toHtmlEscaped()));
    l->setTextInteractionFlags(Qt::LinksAccessibleByMouse | Qt::LinksAccessibleByKeyboard);
    connect(l, &QLabel::linkActivated, this, [this, open] {
        accept();
        open();
    });
    m_form->addRow(tr("%1:").arg(label), l);
}

// ---- from the menu of a song ----------------------------------------------

void MainWindow::addDetailActions(QMenu &menu, const Track &t, bool toAlbum) {
    menu.addAction(tr("Go to Artist"), this, [this, id = t.artistId] { openArtist(id); })
        ->setEnabled(!t.artistId.isEmpty() && t.artistId != QLatin1String("0"));
    if (toAlbum)
        menu.addAction(tr("Go to Album"), this, [this, id = t.id] { goToAlbum(id); });
    menu.addAction(tr("Song Details"), this, [this, t] {
        auto *d = new SongDetails(t.id, t.name, this);
        connect(d, &SongDetails::albumChosen, this, [this](const QString &id, const QString &name) {
            if (m_stack->currentIndex() != 1 || id != m_currentAlbumId)
                openAlbum({id, name, {}, {}, {}});
        });
        connect(d, &SongDetails::artistChosen, this, &MainWindow::openArtist);
        connect(this, &MainWindow::listenerChanging, d, &QDialog::reject);
        d->open();
    });
}

// Songs in lists do not say which album they are on. Who goes elsewhere before the
// answer stays there.
void MainWindow::goToAlbum(const QString &trackId) {
    statusBar()->showMessage(tr("Loading…"));
    const int want = ++m_listGen;
    ask(DZTrackDetailsJSON, trackId, this, [this, want](const QJsonObject &o) {
        if (want != m_listGen)
            return;
        const QString id = str(o, "albumId");
        if (id.isEmpty())
            statusBar()->showMessage(tr("Couldn't open the album"), 3000);
        else if (m_stack->currentIndex() != 1 || id != m_currentAlbumId)
            openAlbum({id, str(o, "albumName"), {}, {}, {}});
    });
}

// ---- the releases of an artist --------------------------------------------

// They replace the few albums of the profile, which stay without an answer.
void MainWindow::loadReleases(const QString &artistId) {
    ask(DZDiscographyJSON, artistId, this, [this, artistId, listener = m_listenerGen](const QJsonObject &o) {
        const QJsonArray all = o.value(QLatin1String("releases")).toArray();
        if (listener != m_listenerGen || artistId != m_currentArtistId || all.isEmpty())
            return;
        QVector<Album> byType[kReleaseTypes];
        for (const QJsonValue &v : all) {
            const QJsonObject r = v.toObject();
            for (int type = 0; type < kReleaseTypes; ++type)
                if (str(r, "type") == QLatin1String(kTypes[type]))
                    byType[type].append({str(r, "id"), str(r, "name"), m_artistName->text(),
                                         str(r, "artworkUrl"), str(r, "releaseDate").left(4)});
        }
        for (int type = 0; type < kReleaseTypes; ++type)
            setReleases(type, byType[type]);
    });
}

// A tab without releases goes. The others are filled, and fetch their covers, once
// they are opened: an artist can have hundreds of singles.
void MainWindow::setReleases(int type, const QVector<Album> &releases) {
    m_releases[type] = releases;
    m_releaseGrids[type]->clear();
    m_artistTabs->setTabVisible(m_artistTabs->indexOf(m_releaseGrids[type]), !releases.isEmpty());
    fillReleases();
}

void MainWindow::fillReleases() {
    for (int type = 0; type < kReleaseTypes; ++type) {
        QListWidget *grid = m_releaseGrids[type];
        if (grid != m_artistTabs->currentWidget() || grid->count())
            continue;
        for (const Album &a : std::as_const(m_releases[type]))
            tagCard(addCard(grid, a.name + '\n' + (a.year.isEmpty() ? a.artistLine : a.year), a.artworkUrl),
                    QStringLiteral("album"), a.id, a.name);
    }
}
