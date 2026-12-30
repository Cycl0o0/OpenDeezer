#include "historyperiod.h"

#include <QComboBox>
#include <QDir>
#include <QFileDialog>
#include <QFileInfo>
#include <QHBoxLayout>
#include <QPushButton>
#include <QStandardPaths>
#include <QtConcurrent>

extern "C" {
#include "libdeezercore.h"
int DZHistoryExportFor(char *listener, char *path, int sinceDays);
}

HistoryPeriod::HistoryPeriod(std::function<QByteArray()> listener) : m_listener(std::move(listener)) {
    m_period = new QComboBox;
    m_period->setAccessibleName(tr("Period"));
    m_period->addItem(tr("Last 7 days"), 7);
    m_period->addItem(tr("Last 30 days"), 30);
    m_period->addItem(tr("All time"), 0);
    m_period->setCurrentIndex(1);
    m_export = new QPushButton(tr("Export…"));
    connect(m_period, &QComboBox::currentIndexChanged, this, &HistoryPeriod::changed);
    connect(m_export, &QPushButton::clicked, this, &HistoryPeriod::save);

    auto *row = new QHBoxLayout(this);
    row->setContentsMargins(0, 0, 0, 0);
    row->addWidget(m_period);
    row->addStretch();
    row->addWidget(m_export);
}

int HistoryPeriod::days() const { return m_period->currentData().toInt(); }

void HistoryPeriod::save() {
    const QByteArray owner = m_listener();
    QFileDialog dlg(this, tr("Export listening history"),
                    QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation));
    dlg.setAcceptMode(QFileDialog::AcceptSave);
    dlg.setNameFilters({tr("Table") + QStringLiteral(" (*.csv)"), QStringLiteral("JSON (*.json)")});
    // The engine picks the format by the ending of the name.
    auto nameFor = [&dlg](const QString &filter) {
        const QString ending = filter.contains(QLatin1String("*.json")) ? QStringLiteral("json") : QStringLiteral("csv");
        const QString name = QFileInfo(dlg.selectedFiles().value(0)).completeBaseName();
        dlg.setDefaultSuffix(ending);
        dlg.selectFile((name.isEmpty() ? QStringLiteral("opendeezer-history") : name) + QLatin1Char('.') + ending);
    };
    dlg.selectFile(QStringLiteral("opendeezer-history.csv"));
    dlg.setDefaultSuffix(QStringLiteral("csv"));
    connect(&dlg, &QFileDialog::filterSelected, &dlg, nameFor);
    connect(this, &HistoryPeriod::listenerChanging, &dlg, &QDialog::reject);
    if (dlg.exec() != QDialog::Accepted)
        return;

    const QString path = dlg.selectedFiles().value(0);
    const int since = days();
    m_export->setEnabled(false);
    // Somebody else may listen once the worker gets its turn: then nothing is written.
    QtConcurrent::run([path, since, owner] {
        return DZHistoryExportFor(QByteArray(owner).data(), QFile::encodeName(path).data(), since) == 1;
    }).then(this, [this, path, owner](bool ok) {
        m_export->setEnabled(true);
        if (owner == m_listener())
            emit exported(QDir::toNativeSeparators(path), ok);
    });
}
