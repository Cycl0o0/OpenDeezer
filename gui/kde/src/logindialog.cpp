#include "logindialog.h"
#include "theme.h"

#include <QAccessible>
#include <QCloseEvent>
#include <QCoreApplication>
#include <QFileInfo>
#include <QFont>
#include <QFrame>
#include <QHBoxLayout>
#include <QLabel>
#include <QLineEdit>
#include <QMetaObject>
#include <QPalette>
#include <QPointer>
#include <QProcess>
#include <QPushButton>
#include <QStandardPaths>
#include <QThreadPool>
#include <QVBoxLayout>
#include <QtConcurrent>

// The Go engine's C API — DZInit + DZSaveARL are needed here.
extern "C" {
#include "libdeezercore.h"
}

namespace {

char *cstr(const QByteArray &b) { return const_cast<char *>(b.constData()); }

} // namespace

LoginDialog::LoginDialog(QWidget *parent) : QDialog(parent) {
    setWindowTitle(tr("Log in — OpenDeezer"));
    setModal(true);
    resize(440, 360);

    auto *v = new QVBoxLayout(this);
    v->setContentsMargins(28, 28, 28, 28);
    v->setSpacing(14);

    auto *title = new QLabel(tr("Welcome to OpenDeezer"));
    QFont tf = title->font();
    tf.setPointSize(tf.pointSize() + 6);
    tf.setBold(true);
    title->setFont(tf);
    v->addWidget(title);

    auto *blurb = new QLabel(tr(
        "Sign in with your Deezer account to start listening. A browser window "
        "opens; we capture your session automatically — no copy/paste needed."));
    blurb->setWordWrap(true);
    v->addWidget(blurb);

    m_webBtn = new QPushButton(tr("Log in with Deezer"));
    m_webBtn->setAccessibleName(tr("Log in with Deezer"));
    m_webBtn->setDefault(true);
    connect(m_webBtn, &QPushButton::clicked, this, &LoginDialog::runHelper);
    v->addWidget(m_webBtn);

    v->addSpacing(8);
    auto *line = new QFrame;
    line->setFrameShape(QFrame::HLine);
    line->setFrameShadow(QFrame::Sunken);
    v->addWidget(line);

    auto *manualLbl = new QLabel(tr("Already have an ARL? Paste it here:"));
    manualLbl->setWordWrap(true);
    v->addWidget(manualLbl);

    auto *row = new QHBoxLayout;
    m_manualEdit = new QLineEdit;
    m_manualEdit->setAccessibleName(tr("ARL token"));
    m_manualEdit->setPlaceholderText(tr("ARL token…"));
    m_manualEdit->setEchoMode(QLineEdit::Password);
    connect(m_manualEdit, &QLineEdit::returnPressed, this, &LoginDialog::submitManual);
    m_manualBtn = new QPushButton(tr("Use this ARL"));
    m_manualBtn->setAccessibleName(tr("Use this ARL"));
    connect(m_manualBtn, &QPushButton::clicked, this, &LoginDialog::submitManual);
    row->addWidget(m_manualEdit, 1);
    row->addWidget(m_manualBtn);
    v->addLayout(row);

    m_status = new QLabel(this);
    m_status->setWordWrap(true);
    m_status->setVisible(false);
    v->addWidget(m_status);

    v->addStretch(1);
}

// Locate the opendeezer-login helper: next to this executable first (where both
// the standalone build and the unified launcher install it), then PATH.
QString LoginDialog::helperPath() const {
    const QString beside = QCoreApplication::applicationDirPath() + "/opendeezer-login";
    if (QFileInfo::exists(beside))
        return beside;
    const QString onPath = QStandardPaths::findExecutable(QStringLiteral("opendeezer-login"));
    if (!onPath.isEmpty())
        return onPath;
    return beside; // report the expected location in the error if missing
}

// Launch the standalone login helper and read the arl it prints to stdout. The
// web view runs entirely in that separate process, so it works in the dlopen'd
// unified launcher and a crash there cannot close this app.
void LoginDialog::runHelper() {
    if (m_verifying || (m_helper && m_helper->state() != QProcess::NotRunning))
        return;
    const QString helper = helperPath();
    if (!QFileInfo::exists(helper)) {
        showError(tr("Login helper not found (%1). Paste your ARL below instead.")
                      .arg(helper));
        return;
    }
    setBusy(true);
    m_status->setPalette(QPalette());
    m_status->setText(tr("Opening Deezer login…"));
    m_status->setVisible(true);

    m_helper = new QProcess(this);
    m_helper->setProgram(helper);
    // Capture the process pointer: on a helper crash Qt emits
    // errorOccurred(Crashed) *before* finished(), so the handlers must not
    // assume m_helper is still set. The crash path is handled solely by
    // finished(); errorOccurred only covers FailedToStart (where finished()
    // is never emitted).
    QProcess *proc = m_helper;
    connect(proc, &QProcess::finished, this,
            [this, proc](int code, QProcess::ExitStatus) {
                const QString out = QString::fromUtf8(proc->readAllStandardOutput()).trimmed();
                proc->deleteLater();
                if (m_helper == proc)
                    m_helper = nullptr;
                if (code == 0 && !out.isEmpty()) {
                    tryArl(out);
                } else {
                    setBusy(false);
                    m_status->setVisible(false); // user closed it / no capture
                }
            });
    connect(proc, &QProcess::errorOccurred, this, [this, proc](QProcess::ProcessError err) {
        if (err != QProcess::FailedToStart)
            return;
        proc->deleteLater();
        if (m_helper == proc)
            m_helper = nullptr;
        setBusy(false);
        showError(tr("Couldn't start the login helper. Paste your ARL below instead."));
    });
    m_helper->start();
}

void LoginDialog::submitManual() {
    const QString arl = m_manualEdit->text().trimmed();
    if (arl.isEmpty()) {
        showError(tr("Enter an ARL, or use \"Log in with Deezer\"."));
        return;
    }
    tryArl(arl);
}

// Verify the ARL with DZInit (blocking network) on a worker thread; on success
// persist it and accept(), otherwise surface an error and let the user retry.
void LoginDialog::tryArl(const QString &arl) {
    if (m_verifying)
        return;
    m_verifying = true;
    setBusy(true);
    m_status->setPalette(QPalette());
    m_status->setText(tr("Verifying your account…"));
    m_status->setVisible(true);

    // This dialog is a stack local in MainWindow. setBusy() only disables the
    // buttons — the modal can still be dismissed via Escape or the window close
    // button while DZInit blocks on a worker (reject()/closeEvent below refuse
    // that while verifying). Belt-and-suspenders: guard the GUI-thread callback
    // with a QPointer and post it through qApp (always outlives the dialog) so
    // neither the queued lambda nor invokeMethod's receiver touches a freed
    // dialog.
    const QByteArray ab = arl.toUtf8();
    QPointer<LoginDialog> self(this);
    QtConcurrent::run([this, self, ab, arl] {
        const int ok = DZInit(cstr(ab));
        const bool offline = !ok && DZLoginErrorKind() == 2;
        QMetaObject::invokeMethod(qApp, [this, self, ok, offline, arl] {
            if (!self)
                return;
            m_verifying = false;
            if (ok) {
                m_arl = arl;
                accept();
                return;
            }
            setBusy(false);
            showError(offline ? tr("Check your connection and try again.")
                              : tr("Login failed — the session was invalid or expired. "
                                   "Please try again."));
        }, Qt::QueuedConnection);
        // The wallet may ask for its password first. The app does not wait for that, also
        // not for this thread, which may be the only one of the pool.
        if (ok) {
            QThreadPool::globalInstance()->releaseThread();
            DZSaveARL(cstr(ab));
            QThreadPool::globalInstance()->reserveThread();
        }
    });
}

void LoginDialog::setBusy(bool busy) {
    if (m_webBtn)
        m_webBtn->setEnabled(!busy);
    if (m_manualBtn)
        m_manualBtn->setEnabled(!busy);
    if (m_manualEdit)
        m_manualEdit->setEnabled(!busy);
}

void LoginDialog::showError(const QString &msg) {
    QPalette p;
    p.setColor(QPalette::WindowText, theme::errorText());
    m_status->setPalette(p);
    m_status->setText(msg);
    m_status->setVisible(true);
    // The label never takes focus, so a screen reader has to be told about it.
    QAccessibleEvent alert(m_status, QAccessible::Alert);
    QAccessible::updateAccessibility(&alert);
}

// Refuse to close while a DZInit verify is in flight on a worker thread: the
// worker still references this dialog, so tearing it down here would free it
// out from under the worker. Escape and QDialog's own close handling both go
// through reject(); the window close button also goes through closeEvent().
void LoginDialog::reject() {
    if (m_verifying)
        return;
    QDialog::reject();
}

void LoginDialog::closeEvent(QCloseEvent *e) {
    if (m_verifying) {
        e->ignore();
        return;
    }
    QDialog::closeEvent(e);
}
