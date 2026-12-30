#pragma once
// The parts of the window that adapt to its width.
#include <QLabel>
#include <QList>
#include <QTableWidget>
#include <QWidget>

class QBoxLayout;
class QListWidget;
class QTabWidget;

// Text that ends in an ellipsis where there is no room for it, line by line. The
// tooltip has all of it, and so does a screen reader.
class ElidedLabel : public QLabel {
public:
    explicit ElidedLabel(const QString &text = QString());
    QSize minimumSizeHint() const override;

protected:
    void paintEvent(QPaintEvent *) override;
    bool event(QEvent *e) override;
};

// Songs: title, artist, album, duration. The first three share the width; a drag
// on a header takes from the next column. A narrow table does without the album.
class TrackTable : public QTableWidget {
public:
    TrackTable();

protected:
    void resizeEvent(QResizeEvent *e) override;
    bool viewportEvent(QEvent *e) override;

private:
    void fit();
    void dragged(int column, int from, int to);
    double m_share[3] = {5, 3, 3};
    bool   m_fitting  = false;
};

// The player bar: one row while everything fits; then the timeline gets a row of
// its own; then the controls that the Playback menu has as well make way.
class TransportBar : public QWidget {
public:
    TransportBar();
    QBoxLayout *row() const { return m_row; }
    // To be called once the row is complete.
    void setParts(QWidget *title, QWidget *timeline, const QList<QWidget *> &spare);
    QSize minimumSizeHint() const override;

protected:
    void resizeEvent(QResizeEvent *e) override;

private:
    enum Form { OneRow, TwoRows, Compact };
    int  widthFor(Form form) const;
    void setForm(Form form);

    QBoxLayout      *m_outer, *m_row;
    QWidget         *m_title = nullptr, *m_timeline = nullptr;
    QList<QWidget *> m_parts, m_spare;
    int              m_timelineAt = 0;
    Form             m_form = OneRow;
};

// A grid of covers with two or three lines of text under each.
QListWidget *coverGrid(const QString &name, int coverSize);
// For a row of covers in a page that scrolls. Shift, a sideways gesture and a drag on its bar move it.
void leaveWheelToPage(QListWidget *row);

// Lists that share a page, one at a time at full height.
QTabWidget *listTabs(std::initializer_list<QWidget *> lists); // titled by accessible name

// Marks the keyboard letter of a menu entry or a label; `used` collects them (playbackmenu.cpp).
QString withMnemonic(QString text, QString &used);
