// Library files. The download folder stays the folder for downloads.
// The save dialog returns a path before the write, and that path is the
// confirm. Import and restore show the file and write only from Save or
// Restore.
#pragma once

#include <QByteArray>
#include <QGroupBox>
#include <QJsonArray>
#include <QJsonObject>
#include <QString>

class QDialog;
class QEvent;
class QLabel;
class QObject;
class QPushButton;
class QTimer;
class QVBoxLayout;

class LibraryFiles : public QGroupBox {
    Q_OBJECT
public:
    // listener: whose library an export is of, as DZListenerKey names them.
    explicit LibraryFiles(const QByteArray &listener, QWidget *parent = nullptr);
    ~LibraryFiles() override;

protected:
    bool eventFilter(QObject *obj, QEvent *ev) override;

private:
    enum Slot { SlotNone, SlotExport, SlotImport, SlotRestore };

    void onExport();
    void onBackup();
    void onImport();
    void onRestore();
    void confirm();
    void refreshButtons();
    void refreshNote();
    void refreshPreview();
    void ensureDialog();
    void present();
    void dropActive();
    void beginExport(const QString &path, const QString &format);
    void beginOpen(const QString &path, bool restore, bool had);
    void finishExport(const QByteArray &json, bool likes);
    void applyStart(bool restore, bool had, const QByteArray &json);
    void applyCommit(bool restore, qint64 gen, const QByteArray &json);
    void publishCode(bool restore, bool had, const QString &code);
    void setCode(bool restore, const QString &code);
    void startPoll();
    bool pollOnce();
    void addNote(const QString &text, bool dim);
    void addHeading(const QString &text);
    void addLines(const QJsonArray &arr);
    QString askFormat();
    QString sentence(const QString &code) const;
    QString lineLabel(const QJsonObject &line) const;
    QString listTitle(const QJsonObject &pl) const;
    QString commitTitle() const;
    static QString likedName(const QString &format);
    static QString saveFilter(const QString &format);

    const QByteArray m_listener;
    QTimer *m_poll = nullptr;
    QDialog *m_preview = nullptr;
    QLabel *m_title = nullptr;
    QVBoxLayout *m_bodyLay = nullptr;
    QPushButton *m_closeBtn = nullptr;
    QPushButton *m_saveBtn = nullptr;
    QPushButton *m_retryBtn = nullptr;
    QPushButton *m_exportBtn = nullptr;
    QPushButton *m_backupBtn = nullptr;
    QPushButton *m_importBtn = nullptr;
    QPushButton *m_restoreBtn = nullptr;
    QLabel *m_noteLabel = nullptr;

    bool m_dead = false;
    bool m_busy = false;
    bool m_picking = false;
    bool m_reading = false;
    bool m_previewOpen = false;
    bool m_activeRestore = false;
    Slot m_slot = SlotNone;
    qint64 m_importGen = 0;
    qint64 m_restoreGen = 0;
    QByteArray m_importJson;
    QByteArray m_restoreJson;
    QString m_importCode;
    QString m_restoreCode;
    QString m_note;
};
