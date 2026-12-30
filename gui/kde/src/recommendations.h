#pragma once

#include <QDialog>
#include <QJsonArray>
#include <QJsonObject>
#include <atomic>
#include <functional>
#include <memory>

class QComboBox;
class QLabel;
class QListWidget;
class QPlainTextEdit;
class QPushButton;
class QStackedWidget;

class Recommendations final : public QDialog {
    Q_OBJECT
public:
    Recommendations(QByteArray listener, std::function<bool()> current, QWidget *parent);
    ~Recommendations() override;

private:
    void load(QString action, QJsonObject fields = {});
    void received(const QJsonObject &reply, bool writing);
    void release();
    void controls();
    void review();
    void cancel();
    void confirm();
    void done(int result) override;

    const QByteArray owner;
    const std::function<bool()> current;
    const std::shared_ptr<std::atomic_bool> active = std::make_shared<std::atomic_bool>(true);
    QComboBox *tabs;
    QLabel *status;
    QStackedWidget *pages;
    QListWidget *list;
    QPushButton *refresh, *next, *change, *approve, *back;
    QLabel *question;
    QPlainTextEdit *details;
    QString tab, handle;
    QJsonArray rows;
    int selection = -1;
    bool pending = false;
};
