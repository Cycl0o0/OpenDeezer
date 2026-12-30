#pragma once
// Asking the engine for the pages that have a file of their own.
#include <QApplication>
#include <QFuture>
#include <QJsonDocument>
#include <QJsonObject>
#include <QPointer>
#include <QtConcurrent>

extern "C" {
#include "libdeezercore.h"
}

// Asks on a worker and gives the answer to `then` on this thread, empty when it failed.
// Nothing happens once `owner` is gone: a window can be closed before (and
// QFuture::then(owner, ...) would crash).
template <typename Call, typename Then>
void ask(Call call, const QString &id, QObject *owner, Then then) {
    QtConcurrent::run([call, id] {
        QByteArray arg = id.toUtf8();
        char *json = call(arg.data());
        const QJsonObject o = QJsonDocument::fromJson(json).object();
        DZFree(json);
        return o.contains(QLatin1String("error")) ? QJsonObject() : o;
    }).then(qApp, [owner = QPointer<QObject>(owner), then](const QJsonObject &o) {
        if (owner)
            then(o);
    });
}

inline QString str(const QJsonObject &o, const char *key) { return o.value(QLatin1String(key)).toString(); }

// The language the window is in, "en" without a catalog for the listener's. Deezer writes
// the names of genres in it, and would else take that of the country.
QString shownLanguage();
