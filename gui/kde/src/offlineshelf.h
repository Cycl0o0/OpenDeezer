#pragma once

#include <QDialog>
#include <QJsonArray>
#include <QJsonObject>
#include <QTimer>
#include <functional>

class QPlainTextEdit;
class QLabel;
class QListWidget;
class QProgressBar;
class QPushButton;
class QTableWidget;
class MainWindow;

// The dialog observes one engine-owned transfer. Closing the window only
// detaches the observer. Approval and cancellation are tied to the exact job.
class OfflineShelf final : public QDialog {
    Q_OBJECT
public:
    OfflineShelf(MainWindow &window, const QByteArray &listener);
    void openShelf(const QJsonObject &source);

private:
    using Reply = std::function<void(const QJsonObject &)>;
    void request(QJsonObject cmd, Reply reply);
    void send(QJsonObject cmd);
    void observe(QJsonObject result, bool first);
    void snapshot(Reply done);
    void install(const QJsonArray &lists);
    void select(int row);
    void controls();
    void showTransfer();
    void play(int row);
    void removeSelected();
    void fail(const QString &code);
    QString message(const QString &status) const;
    bool current() const;

    MainWindow &w;
    const QByteArray owner;
    const int generation;
    const bool online;
    const bool paid;
    QTimer poll;
    bool pending = false;
    QJsonObject job;
    QJsonArray lists;
    QListWidget *library;
    QTableWidget *songs;
    QLabel *summary, *notice;
    QPushButton *save, *cancel, *sync, *forget, *listen;
    QProgressBar *progress;
    QPushButton *omitted;
    QPlainTextEdit *details;
};