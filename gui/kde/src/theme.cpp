#include "theme.h"

#include <QApplication>
#include <QEvent>
#include <QPalette>

#include <cmath>

namespace {

enum class Scheme { Unset, Light, Dark, Contrast };
Scheme g_scheme = Scheme::Unset;

double luminance(const QColor &c) {
    auto lin = [](double v) {
        return v <= 0.03928 ? v / 12.92 : std::pow((v + 0.055) / 1.055, 2.4);
    };
    return 0.2126 * lin(c.redF()) + 0.7152 * lin(c.greenF()) + 0.0722 * lin(c.blueF());
}

double contrast(const QColor &a, const QColor &b) {
    const double la = luminance(a), lb = luminance(b);
    return (qMax(la, lb) + 0.05) / (qMin(la, lb) + 0.05);
}

// Qt 6.4 has no query for high contrast, so it is read off the palette: only
// black on white or white on black gets above 19:1. Breeze Light is 13:1,
// Breeze Dark 15:1 and Fusion 18:1.
Scheme currentScheme() {
    const QPalette p = QGuiApplication::palette();
    const QColor window = p.color(QPalette::Active, QPalette::Window);
    const QColor text   = p.color(QPalette::Active, QPalette::WindowText);
    if (contrast(window, text) > 19.0)
        return Scheme::Contrast;
    return luminance(window) < luminance(text) ? Scheme::Dark : Scheme::Light;
}

void applyAccent() {
    const Scheme s = currentScheme();
    if (s == g_scheme)
        return; // also ends the palette-change event our own setPalette() sends
    g_scheme = s;

    // Only the roles set here override the system; Qt fills in the others and
    // keeps them current. In high contrast nothing is overridden.
    QPalette p;
    if (s != Scheme::Contrast) {
        const bool dark = s == Scheme::Dark;
        const QColor fill = dark ? QColor(0x9B, 0x40, 0xF2) : QColor(0x8A, 0x1F, 0xE6);
        const QColor link = dark ? QColor(0xC0, 0x8B, 0xFF) : QColor(0x7B, 0x1F, 0xD6);
        for (QPalette::ColorGroup g : {QPalette::Active, QPalette::Inactive}) {
            p.setColor(g, QPalette::Highlight, fill);
            p.setColor(g, QPalette::HighlightedText, Qt::white);
            p.setColor(g, QPalette::Link, link);
#if QT_VERSION >= QT_VERSION_CHECK(6, 6, 0)
            p.setColor(g, QPalette::Accent, fill);
#endif
        }
    }
    QApplication::setPalette(p);
}

class PaletteWatcher : public QObject {
public:
    using QObject::QObject;
    bool eventFilter(QObject *, QEvent *e) override {
        if (e->type() == QEvent::ApplicationPaletteChange)
            applyAccent();
        return false;
    }
};

} // namespace

namespace theme {

void install(QApplication &app) {
    applyAccent();
    app.installEventFilter(new PaletteWatcher(&app));
}

QColor accentText() {
    return QGuiApplication::palette().color(QPalette::Active, QPalette::Link);
}

QColor errorText() {
    switch (g_scheme) {
    case Scheme::Contrast:
        return QGuiApplication::palette().color(QPalette::Active, QPalette::WindowText);
    case Scheme::Dark:
        return QColor(0xFF, 0x8A, 0x80);
    default:
        return QColor(0xB3, 0x26, 0x1E);
    }
}

QPixmap artPlaceholder(int size) {
    const QPalette p = QGuiApplication::palette();
    const QColor base = p.color(QPalette::Active, QPalette::Base);
    const QColor text = p.color(QPalette::Active, QPalette::Text);
    auto mix = [](int a, int b) { return a + (b - a) * 15 / 100; };
    QPixmap pm(size, size);
    pm.fill(QColor(mix(base.red(), text.red()), mix(base.green(), text.green()),
                   mix(base.blue(), text.blue())));
    return pm;
}

QIcon icon(std::initializer_list<const char *> names) {
    for (const char *n : names) {
        const QIcon i = QIcon::fromTheme(QString::fromLatin1(n));
        if (!i.isNull())
            return i;
    }
    return QIcon();
}

} // namespace theme
