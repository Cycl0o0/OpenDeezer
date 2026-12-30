#pragma once
// The period of the listening stats, and the button that saves the history of it.
#include <QWidget>
#include <functional>

class QComboBox;
class QPushButton;

class HistoryPeriod : public QWidget {
    Q_OBJECT

public:
    // listener: the DZListenerKey of who is on screen.
    explicit HistoryPeriod(std::function<QByteArray()> listener);
    int days() const; // 0: all time

signals:
    void changed();
    void listenerChanging();
    void exported(const QString &path, bool ok);

private:
    void save();
    std::function<QByteArray()> m_listener;
    QComboBox   *m_period;
    QPushButton *m_export;
};
