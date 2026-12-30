#pragma once
// What Deezer knows about an album or a song besides its name: the line under the
// title of an album, and the window about a song. The releases of an artist and the
// menu entries that lead here are in details.cpp too.
#include <QDialog>

#include "layout.h"

class QFormLayout;
class QJsonObject;

// "EP · March 7, 2001 · 8 tracks · 1 h 2 min · Electro, Pop · Source Records"
class AlbumLine : public ElidedLabel {
    Q_OBJECT

public:
    void showAlbum(const QString &id); // empty: this list is not an album

signals:
    void artistKnown(const QString &name);

private:
    QString m_id;
};

class SongDetails : public QDialog {
    Q_OBJECT

public:
    SongDetails(const QString &id, const QString &title, QWidget *parent);

signals:
    void albumChosen(const QString &id, const QString &name);
    void artistChosen(const QString &id);

private:
    void fill(const QJsonObject &song);
    void addText(const QString &label, const QString &text);
    void addLink(const QString &label, const QString &text, std::function<void()> open);
    QFormLayout *m_form;
};
