// The Playback menu, and the keys that the menu and the focused widget both want.
#include "layout.h"
#include "mainwindow.h"
#include "theme.h"

#include <QAbstractButton>
#include <QAction>
#include <QActionGroup>
#include <QApplication>
#include <QComboBox>
#include <QKeyEvent>
#include <QLineEdit>
#include <QMenu>
#include <QMenuBar>
#include <QMouseEvent>
#include <QSlider>
#include <QStyle>
#include <QToolButton>
#include <QtConcurrent>

extern "C" void DZSetRepeat(int mode); // 0=off, 1=all, 2=one
extern "C" int  DZConnectedOwnMusic(void); // see mainwindow.cpp

// Underlines a letter that `used` does not have yet, for the keyboard. Done from
// the translated text, so translators do not have to.
QString withMnemonic(QString text, QString &used) {
    text.remove(QLatin1Char('&'));
    for (int i = 0; i < text.size(); ++i) {
        const QChar c = text.at(i).toLower();
        if (c.isLetter() && c.unicode() < 0x2e80 && !used.contains(c)) { // no key types a Chinese character
            used += c;
            return text.insert(i, QLatin1Char('&'));
        }
    }
    return text;
}

void MainWindow::addMnemonics(QMenu *menu) {
    QString used;
    for (QAction *a : menu->actions()) {
        const QString text = withMnemonic(a->text(), used);
        if (a->text() != text)
            a->setText(text);
    }
}

void MainWindow::buildPlaybackMenu() {
    auto *menu = menuBar()->addMenu(tr("&Playback"));
    auto add = [this, menu](const QIcon &icon, const QString &text, const QKeySequence &key,
                            auto slot, bool repeats = false) {
        QAction *a = menu->addAction(icon, text);
        a->setShortcut(key);
        a->setAutoRepeat(repeats); // while the key is held
        a->setEnabled(false);      // until tick() says otherwise
        connect(a, &QAction::triggered, this, slot);
        return a;
    };
    const QStyle *st = style();
    QAction *play = add(st->standardIcon(QStyle::SP_MediaPlay), tr("Play"), Qt::Key_Space,
                        &MainWindow::togglePause);
    QAction *nextAct = add(st->standardIcon(QStyle::SP_MediaSkipForward), tr("Next"),
                           Qt::CTRL | Qt::Key_Right, &MainWindow::skipForward);
    QAction *prevAct = add(st->standardIcon(QStyle::SP_MediaSkipBackward), tr("Previous"),
                           Qt::CTRL | Qt::Key_Left, &MainWindow::skipBack);
    // Two steps of the seek slider, which waits for a held key to settle.
    auto seek = [this](QAbstractSlider::SliderAction step) {
        m_seek->triggerAction(step);
        m_seek->triggerAction(step);
    };
    QAction *fwd = add(st->standardIcon(QStyle::SP_MediaSeekForward), tr("Forward 10 seconds"),
                       Qt::SHIFT | Qt::Key_Right,
                       [seek] { seek(QAbstractSlider::SliderSingleStepAdd); }, true);
    QAction *rew = add(st->standardIcon(QStyle::SP_MediaSeekBackward), tr("Back 10 seconds"),
                       Qt::SHIFT | Qt::Key_Left,
                       [seek] { seek(QAbstractSlider::SliderSingleStepSub); }, true);

    menu->addSeparator();
    QAction *shuffle = add(theme::icon({"media-playlist-shuffle"}), tr("Shuffle"), {},
                           [this](bool on) { m_shuffleBtn->setChecked(on); });
    shuffle->setCheckable(true);
    auto *repeat = menu->addMenu(theme::icon({"media-playlist-repeat"}), tr("Repeat"));
    repeat->setEnabled(false);
    auto *modes = new QActionGroup(repeat);
    for (const QString &text : {tr("Off"), tr("All"), tr("One")}) {
        const int mode = modes->actions().size();
        QAction *a = modes->addAction(repeat->addAction(text));
        a->setCheckable(true);
        connect(a, &QAction::triggered, this, [this, mode] {
            applyRepeatButton(mode);
            QtConcurrent::run([mode] { DZSetRepeat(mode); });
        });
    }

    menu->addMenu(speedMenu());

    menu->addSeparator();
    QAction *up = add(theme::icon({"audio-volume-high"}), tr("Increase volume"),
                      Qt::CTRL | Qt::Key_Up,
                      [this] { m_vol->triggerAction(QAbstractSlider::SliderSingleStepAdd); }, true);
    QAction *down = add(theme::icon({"audio-volume-low"}), tr("Decrease volume"),
                        Qt::CTRL | Qt::Key_Down,
                        [this] { m_vol->triggerAction(QAbstractSlider::SliderSingleStepSub); }, true);
    // Muting is a volume of zero that remembers where it came from.
    QAction *mute = add(theme::icon({"audio-volume-muted"}), tr("Mute"), Qt::CTRL | Qt::Key_M,
                        [this](bool on) {
                            if (on)
                                m_volumeBeforeMute = m_vol->value();
                            m_vol->setValue(on ? 0 : m_volumeBeforeMute > 0 ? m_volumeBeforeMute : 50);
                        });
    mute->setCheckable(true);

    menu->addSeparator();
    QAction *like = add(theme::icon({"love", "emblem-favorite", "starred"}), tr("Add to Liked Songs"),
                        Qt::CTRL | Qt::SHIFT | Qt::Key_L, &MainWindow::toggleLikeCurrent);
    QAction *lyrics = add(theme::icon({"view-media-lyrics", "text-x-generic"}), tr("Lyrics"),
                          Qt::CTRL | Qt::Key_L, &MainWindow::openLyrics);
    QAction *artist = add(theme::icon({"view-media-artist", "im-user", "user"}), tr("Go to Artist"), {},
                          &MainWindow::openArtistForCurrent);
    QAction *album = add(theme::icon({"view-media-album-cover", "media-optical-audio", "media-optical"}),
                         tr("Go to Album"), {}, &MainWindow::openAlbumForCurrent);
    menu->addSeparator();
    QAction *cast = add(theme::icon({"network-wireless", "video-display"}), tr("Connect to a device"), {},
                        &MainWindow::openConnectPicker);

    connect(menu, &QMenu::aboutToShow, this, [menu, repeat] {
        addMnemonics(menu);
        addMnemonics(repeat);
    });

    m_syncPlayback = [=](bool playing) {
        const bool song = m_hasCurrent && !m_currentIsEpisode;
        const int volume = m_vol->value();
        // Set only on a change: an open menu keeps its underlined letters.
        if (play->data().toBool() != playing) {
            play->setData(playing);
            play->setText(playing ? tr("Pause") : tr("Play"));
            play->setIcon(style()->standardIcon(playing ? QStyle::SP_MediaPause : QStyle::SP_MediaPlay));
        }
        for (QAction *a : {play, fwd, rew, lyrics, artist})
            a->setEnabled(m_hasCurrent);
        const bool episode = m_currentIsEpisode && !castingNow();
        if (nextAct->data().toBool() != episode) {
            nextAct->setData(episode);
            nextAct->setText(episode ? tr("Forward 30 seconds") : tr("Next"));
            prevAct->setText(episode ? tr("Back 15 seconds") : tr("Previous"));
        }
        for (QAction *a : {nextAct, prevAct})
            a->setEnabled(episode || !m_queue.isEmpty() || (castingNow() && DZConnectedOwnMusic()));
        for (QAction *a : {shuffle, mute, cast})
            a->setEnabled(true);
        repeat->setEnabled(true);
        shuffle->setChecked(m_shuffle);
        modes->actions().at(m_repeat)->setChecked(true);
        up->setEnabled(volume < 100);
        down->setEnabled(volume > 0);
        mute->setChecked(volume == 0);
        like->setEnabled(song);
        album->setEnabled(song);
        const bool liked = song && m_likedIds.contains(m_current.id);
        if (like->data().toBool() != liked) {
            like->setData(liked);
            like->setText(liked ? tr("Remove from Liked Songs") : tr("Add to Liked Songs"));
        }
    };
    qApp->installEventFilter(this);
}

// Before a shortcut runs, Qt asks the focused widget whether it wants the key.
// Buttons and combo boxes do not claim Space, so it would play or pause instead
// of pressing them; text fields do not claim every arrow that moves the cursor.
bool MainWindow::eventFilter(QObject *o, QEvent *e) {
    if (e->type() == QEvent::ShortcutOverride) {
        const auto *k = static_cast<QKeyEvent *>(e);
        const bool arrow = k->key() == Qt::Key_Left || k->key() == Qt::Key_Right;
        if ((k->key() == Qt::Key_Space && !(k->modifiers() & ~Qt::KeypadModifier) &&
             (qobject_cast<QAbstractButton *>(o) || qobject_cast<QComboBox *>(o))) ||
            (arrow && !(k->modifiers() & Qt::AltModifier) && qobject_cast<QLineEdit *>(o))) {
            e->accept();
            return true;
        }
    } else if (e->type() == QEvent::MouseButtonPress && isActiveWindow() &&
               static_cast<QMouseEvent *>(e)->button() == Qt::BackButton) {
        goBack();
        return true;
    }
    return QMainWindow::eventFilter(o, e);
}
