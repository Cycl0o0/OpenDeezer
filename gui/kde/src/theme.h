#pragma once
// Colors on top of the system palette. The app keeps every Plasma color (light,
// dark, high contrast) and only sets the accent: selections, focus and links
// are Deezer purple, in a tone that stays readable on the current scheme.
#include <QColor>
#include <QIcon>
#include <QPixmap>
#include <QString>

class QApplication;

namespace theme {

// Sets the accent, and sets it again whenever the system palette changes.
void install(QApplication &app);

// Text in the accent color, at least 4.5:1 on window and view backgrounds.
// QLabels should use setForegroundRole(QPalette::Link) instead, which follows
// a theme change on its own.
QColor accentText();
QColor errorText();

// Square drawn where cover art is missing or still loading.
QPixmap artPlaceholder(int size);

// The first of these theme icons that exists; null when none does.
QIcon icon(std::initializer_list<const char *> names);

} // namespace theme
