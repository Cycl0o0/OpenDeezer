#include "logindialog.h"

#include <QCloseEvent>
#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QFont>
#include <QFrame>
#include <QHBoxLayout>
#include <QLabel>
#include <QLineEdit>
#include <QMetaObject>
#include <QPointer>
#include <QProcess>
#include <QPushButton>
#include <QStandardPaths>
#include <QVBoxLayout>
#include <QtConcurrent>

#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>
#include <utility>

// The Go engine's C API — DZInit + DZTightenConfig are needed here.
extern "C" {
#include "libdeezercore.h"
}
extern "C" void DZTightenConfig(void);

namespace {

const char *kAccent = "#A238FF"; // Deezer "Electric Violet"

char *cstr(const QByteArray &b) { return const_cast<char *>(b.constData()); }

// Write arl.txt with owner-only permissions (0600) under a 0700 directory so
// the session cookie is never readable by other local accounts, even briefly.
void writePrivateArl(const QString &path, const QByteArray &arlBytes) {
    const QString dir = QFileInfo(path).absolutePath();
    QDir().mkpath(dir);
    const QByteArray dirUtf8 = QFile::encodeName(dir);
    ::chmod(dirUtf8.constData(), 0700);

    const QByteArray pathUtf8 = QFile::encodeName(path);
    const int fd = ::open(pathUtf8.constData(),
                          O_WRONLY | O_CREAT | O_TRUNC | O_NOFOLLOW, 0600);
    if (fd >= 0) {
        ::fchmod(fd, 0600);
        const QByteArray payload = arlBytes + '\n';
        qsizetype written = 0;
        while (written < payload.size()) {
            const ssize_t n = ::write(fd, payload.constData() + written,
                                      static_cast<size_t>(payload.size() - written));
            if (n <= 0)
                break;
            written += n;
        }
        ::close(fd);
    }
    DZTightenConfig();
}

} // namespace

LoginDialog::LoginDialog(QString arlPath, QWidget *parent)
    : QDialog(parent), m_arlPath(std::move(arlPath)) {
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
    m_webBtn->setMinimumHeight(40);
    m_webBtn->setStyleSheet(
        QString("QPushButton{background:%1;color:white;border:none;border-radius:6px;"
                "font-weight:bold;padding:8px 16px;}"
                "QPushButton:hover{background:#B45CFF;}"
                "QPushButton:disabled{background:#5A4070;color:#CCC;}")
            .arg(kAccent));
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
    m_status->setStyleSheet(QString());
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
    m_status->setStyleSheet(QString());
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
        QMetaObject::invokeMethod(qApp, [this, self, ok, arl] {
            if (!self)
                return;
            m_verifying = false;
            if (ok) {
                m_arl = arl;
                writePrivateArl(m_arlPath, arl.toUtf8());
                accept();
                return;
            }
            setBusy(false);
            showError(tr(
                "Login failed — the session was invalid or expired. Please try again."));
        }, Qt::QueuedConnection);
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
    m_status->setStyleSheet(QStringLiteral("color:#D32F2F;"));
    m_status->setText(msg);
    m_status->setVisible(true);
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
