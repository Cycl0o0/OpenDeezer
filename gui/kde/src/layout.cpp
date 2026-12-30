#include "layout.h"
#include "mainwindow.h"

#include <QBoxLayout>
#include <QDockWidget>
#include <QHeaderView>
#include <QHelpEvent>
#include <QListWidget>
#include <QPainter>
#include <QScopedValueRollback>
#include <QScrollBar>
#include <QSettings>
#include <QSplitter>
#include <QTabWidget>
#include <QToolTip>
#include <QWheelEvent>

// ---- text -------------------------------------------------------------------

ElidedLabel::ElidedLabel(const QString &text) : QLabel(text) {
    setTextFormat(Qt::PlainText);
    setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
}

QSize ElidedLabel::minimumSizeHint() const {
    return {fontMetrics().averageCharWidth() * 6, QLabel::minimumSizeHint().height()};
}

void ElidedLabel::paintEvent(QPaintEvent *) {
    QPainter p(this);
    const QFontMetrics fm = fontMetrics();
    const QStringList lines = text().split(QLatin1Char('\n'));
    const QRect all = contentsRect();
    int y = all.top() + (all.height() - int(lines.size()) * fm.lineSpacing()) / 2;
    p.setPen(palette().color(foregroundRole()));
    for (const QString &line : lines) {
        p.drawText(QRect(all.left(), y, all.width(), fm.lineSpacing()),
                   int(Qt::AlignLeading | Qt::AlignVCenter) | Qt::TextSingleLine,
                   fm.elidedText(line, Qt::ElideRight, all.width()));
        y += fm.lineSpacing();
    }
}

bool ElidedLabel::event(QEvent *e) {
    if (e->type() == QEvent::ToolTip) {
        const bool cut = QLabel::sizeHint().width() > width();
        QToolTip::showText(static_cast<QHelpEvent *>(e)->globalPos(), cut ? text() : QString(), this);
        return true;
    }
    return QLabel::event(e);
}

// ---- songs --------------------------------------------------------------------

TrackTable::TrackTable() : QTableWidget(0, 4) {
    verticalHeader()->setVisible(false);
    verticalHeader()->setDefaultSectionSize(qMax(48, fontMetrics().height() + 12));
    setIconSize(QSize(40, 40));
    setEditTriggers(NoEditTriggers);
    setSelectionBehavior(SelectRows);
    setSelectionMode(SingleSelection);
    setShowGrid(false);
    setWordWrap(false);
    setTabKeyNavigation(false); // Tab leaves the table instead of visiting every cell
    QHeaderView *h = horizontalHeader();
    h->setMinimumSectionSize(fontMetrics().averageCharWidth() * 8);
    h->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    connect(h, &QHeaderView::sectionResized, this, &TrackTable::dragged);
}

void TrackTable::resizeEvent(QResizeEvent *e) {
    QTableWidget::resizeEvent(e);
    fit();
}

void TrackTable::fit() {
    QScopedValueRollback<bool> guard(m_fitting, true);
    const int room = viewport()->width() - columnWidth(3);
    const bool album = room >= fontMetrics().averageCharWidth() * 56;
    setColumnHidden(2, !album);
    const double sum  = m_share[0] + m_share[1] + (album ? m_share[2] : 0);
    const int    text = room - iconSize().width(); // the title has the cover as well
    const int artistWidth = int(text * m_share[1] / sum);
    const int albumWidth  = album ? int(text * m_share[2] / sum) : 0;
    setColumnWidth(1, artistWidth);
    if (album)
        setColumnWidth(2, albumWidth);
    setColumnWidth(0, room - artistWidth - albumWidth);
}

void TrackTable::dragged(int column, int from, int to) {
    if (m_fitting)
        return;
    const int next = column + 1;
    if (next < 3 && !isColumnHidden(next)) {
        const int cover = column == 0 ? iconSize().width() : 0;
        const int both  = from - cover + columnWidth(next);
        const int least = horizontalHeader()->minimumSectionSize();
        // Shares count against each other, so a hidden album keeps its own.
        const double sum = m_share[column] + m_share[next];
        m_share[next]   = sum * qBound(least, both - (to - cover), qMax(least, both - least)) / qMax(1, both);
        m_share[column] = sum - m_share[next];
    }
    fit(); // the duration, or an edge without a neighbour
}

bool TrackTable::viewportEvent(QEvent *e) {
    if (e->type() == QEvent::ToolTip) {
        const auto *help = static_cast<QHelpEvent *>(e);
        const QTableWidgetItem *it = itemAt(help->pos());
        if (it) {
            const int icon = it->icon().isNull() ? 0 : iconSize().width();
            const bool cut = fontMetrics().horizontalAdvance(it->text()) + icon + 12 > columnWidth(it->column());
            QToolTip::showText(help->globalPos(), cut ? it->text() : QString(), viewport());
            return true;
        }
    }
    return QTableWidget::viewportEvent(e);
}

// ---- player bar -----------------------------------------------------------------

TransportBar::TransportBar() {
    m_outer = new QBoxLayout(QBoxLayout::TopToBottom, this);
    m_outer->setContentsMargins(10, 8, 10, 8);
    m_outer->setSpacing(4);
    m_row = new QBoxLayout(QBoxLayout::LeftToRight);
    m_outer->addLayout(m_row);
}

void TransportBar::setParts(QWidget *title, QWidget *timeline, const QList<QWidget *> &spare) {
    m_title      = title;
    m_timeline   = timeline;
    m_spare      = spare;
    m_timelineAt = m_row->indexOf(timeline);
    for (int i = 0; i < m_row->count(); ++i)
        m_parts << m_row->itemAt(i)->widget();
    m_row->setStretchFactor(title, 1);
    m_row->setStretchFactor(timeline, 2);
}

int TransportBar::widthFor(Form form) const {
    const int em = fontMetrics().averageCharWidth();
    const int gap = m_row->spacing();
    const QMargins m = m_outer->contentsMargins();
    int w = m.left() + m.right() - gap;
    for (QWidget *p : m_parts) {
        if ((form != OneRow && p == m_timeline) || (form == Compact && m_spare.contains(p)))
            continue;
        if (p == m_title)
            w += em * (form == Compact ? 16 : 24); // the badges take from this
        else if (p == m_timeline)
            w += em * 36;
        else if (p->isHidden() && !m_spare.contains(p))
            continue; // a badge
        else
            w += qBound(p->minimumWidth(), p->sizeHint().width(), p->maximumWidth());
        w += gap;
    }
    return w;
}

void TransportBar::setForm(Form form) {
    if (form == m_form)
        return;
    m_row->removeWidget(m_timeline);
    m_outer->removeWidget(m_timeline);
    if (form == OneRow)
        m_row->insertWidget(m_timelineAt, m_timeline, 2);
    else
        m_outer->insertWidget(0, m_timeline);
    for (QWidget *p : m_spare)
        p->setVisible(form != Compact);
    m_form = form;
    updateGeometry();
}

// Not the layout's own: it would never let the bar shrink to its next form.
QSize TransportBar::minimumSizeHint() const {
    return {widthFor(Compact), QWidget::minimumSizeHint().height()};
}

void TransportBar::resizeEvent(QResizeEvent *e) {
    QWidget::resizeEvent(e);
    setForm(width() >= widthFor(OneRow) ? OneRow : width() >= widthFor(TwoRows) ? TwoRows : Compact);
}

// ---- pages ------------------------------------------------------------------------

QListWidget *coverGrid(const QString &name, int coverSize) {
    auto *g = new QListWidget;
    g->setAccessibleName(name);
    g->setViewMode(QListView::IconMode);
    g->setIconSize(QSize(coverSize, coverSize));
    g->setGridSize(QSize(coverSize + 30, coverSize + g->fontMetrics().lineSpacing() * 3 + 10));
    g->setResizeMode(QListView::Adjust);
    g->setMovement(QListView::Static);
    g->setWordWrap(true);
    return g;
}

namespace {

class WheelToPage : public QObject {
public:
    using QObject::QObject;

protected:
    bool eventFilter(QObject *, QEvent *e) override {
        if (e->type() != QEvent::Wheel)
            return false;
        auto *w = static_cast<QWheelEvent *>(e);
        if (w->modifiers() || qAbs(w->angleDelta().x()) > qAbs(w->angleDelta().y()))
            return false;
        w->ignore(); // the parent gets it
        return true;
    }
};

} // namespace

void leaveWheelToPage(QListWidget *row) {
    auto *filter = new WheelToPage(row);
    row->viewport()->installEventFilter(filter);
    row->horizontalScrollBar()->installEventFilter(filter); // it comes under the pointer as the page moves
}

QTabWidget *listTabs(std::initializer_list<QWidget *> lists) {
    auto *tabs = new QTabWidget;
    tabs->setDocumentMode(true);
    for (QWidget *w : lists)
        tabs->addTab(w, w->accessibleName().replace(QLatin1Char('&'), QLatin1String("&&")));
    return tabs;
}

// ---- window -------------------------------------------------------------------------

void MainWindow::restoreWindow() {
    resize(1100, 720);
    const QSettings s(settingsPath(), QSettings::IniFormat);
    restoreGeometry(s.value(QStringLiteral("window/geometry")).toByteArray());
    m_splitter->restoreState(s.value(QStringLiteral("window/sidebar")).toByteArray());
    m_queueWanted = !restoreState(s.value(QStringLiteral("window/panels")).toByteArray()) ||
                    !m_queueDock->isHidden();
    m_queueDock->hide(); // until finishLogin
}

void MainWindow::saveWindow() {
    QSettings s(settingsPath(), QSettings::IniFormat);
    s.setValue(QStringLiteral("window/geometry"), saveGeometry());
    s.setValue(QStringLiteral("window/sidebar"), m_splitter->saveState());
    if (m_loggedIn) // else Up Next is hidden for another reason
        s.setValue(QStringLiteral("window/panels"), saveState());
}
