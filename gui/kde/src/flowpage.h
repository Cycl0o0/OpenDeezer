#pragma once

#include "mainwindow.h"

class QComboBox;
class QMessageBox;

// The visible preview and the playing queue have independent lifetimes.
class FlowPage final : public QWidget {
    Q_OBJECT
public:
    explicit FlowPage(MainWindow &window);
    void openPage();
    void browse(const QString &tuner = {});
    void dismiss();
    void retire();
    void markRows();
    void tick(int state);
    bool isActivating() const { return activating; }
    bool isRefilling() const { return refilling; }
    bool ownsQueue() const { return !active.isEmpty(); }

private:
    using Reply = std::function<void(const QJsonObject &)>;
    void request(QJsonObject command, Reply done);
    void release(const QString &handle);
    void controls();
    void play(int row);
    void discover(const QString &selected);
    void settings(const QString &id);
    void confirm(QJsonObject command, const QString &question);
    bool adopt(qint64 expected, const QVector<Track> &prefix, int row = -1);

    MainWindow &w;
    QTableWidget *table;
    QComboBox *choices;
    QLabel *status;
    QListWidget *groups;
    QPushButton *fresh, *review, *reset, *feedback;
    QMessageBox *prompt = nullptr;
    QVector<Track> rows;
    QString preview, active, activeTuner;
    qint64 version = -1;
    int page = 0, attempted = -1;
    bool pending = false, activating = false, refilling = false, ended = false;
    QThreadPool previews;
};
