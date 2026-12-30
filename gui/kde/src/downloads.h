#pragma once

#include <QDialog>
#include <QJsonObject>
#include <QTimer>

class QLabel;
class QPushButton;
class QTableWidget;
class QVBoxLayout;

class Downloads final : public QDialog {
    Q_OBJECT
public:
    QString notice() const { return uncertain ? tr("Check the queue before trying again.") : QString(); }
    Downloads(QWidget *parent, QByteArray owner, QString kind, QString id, QString name,
              int quality, bool high, bool lossless);

private:
    void form(QVBoxLayout *layout, QString kind, QString id, QString name,
              int quality, bool high, bool lossless);
    void request(QJsonObject command = {});
    void render(const QJsonObject &result);
    void page(QString job, int offset);
    QString status(const QJsonObject &item) const;
    void controls();

    const QByteArray listener;
    QString scope, job, pressedJob;
    int offset = 0;
    int revision = 0;
    bool uncertain = false;
    bool writing = false;
    bool loaded = false;
    QTimer poll;
    QLabel *message, *heading;
    QTableWidget *table;
    QWidget *editor = nullptr;
    QPushButton *submit = nullptr;
    QPushButton *back, *previous, *next, *cancel, *retry, *remove, *folder, *refresh;
    QJsonObject summary;
};
