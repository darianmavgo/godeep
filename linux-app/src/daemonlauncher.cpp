#include "daemonlauncher.h"

#include "hostipcclient.h"

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QProcess>
#include <QStandardPaths>

// How long a freshly started daemon gets to open its socket. Booting the
// kernel takes well under a second; the rest is slack for a cold disk.
static constexpr int StartTimeoutMs = 10000;

DaemonLauncher::DaemonLauncher(HostIpcClient *client, const QString &socketPath, QObject *parent)
    : QObject(parent), m_client(client), m_socketPath(socketPath) {
    m_retry.setSingleShot(true);
    m_retry.setInterval(200);
    connect(&m_retry, &QTimer::timeout, this, &DaemonLauncher::attempt);
    connect(m_client, &HostIpcClient::connected, this, [this] {
        if (!m_active)
            return;
        m_active = false;
        m_retry.stop();
        emit ready();
    });
    connect(m_client, &HostIpcClient::connectionFailed, this, &DaemonLauncher::onConnectionFailed);
}

QString DaemonLauncher::daemonExecutable(const QString &appDir) {
    const QString env = qEnvironmentVariable("GODEEP_BIN");
    if (!env.isEmpty())
        return env;
    const QString sibling = appDir + "/godeep";
    if (QFileInfo(sibling).isExecutable())
        return sibling;
    return QStandardPaths::findExecutable("godeep");
}

void DaemonLauncher::start() {
    m_active = true;
    m_spawned = false;
    m_elapsed.start();
    emit progress(tr("Connecting to godeep…"));
    attempt();
}

void DaemonLauncher::attempt() {
    if (m_active)
        m_client->connectTo(m_socketPath);
}

void DaemonLauncher::onConnectionFailed(const QString &error) {
    if (!m_active)
        return;
    m_lastError = error;
    if (!m_spawned) {
        m_spawned = true;
        QString spawnError;
        if (!spawnDaemon(&spawnError)) {
            m_active = false;
            emit failed(spawnError);
            return;
        }
        emit progress(tr("Starting the godeep daemon…"));
    }
    if (m_elapsed.elapsed() > StartTimeoutMs) {
        m_active = false;
        emit failed(tr("godeep did not open %1 within %2 s: %3")
                        .arg(m_socketPath).arg(StartTimeoutMs / 1000).arg(m_lastError));
        return;
    }
    m_retry.start();
}

bool DaemonLauncher::spawnDaemon(QString *error) {
    const QString exe = daemonExecutable(QCoreApplication::applicationDirPath());
    if (exe.isEmpty()) {
        *error = tr("The godeep binary was not found beside godeep-ui or in $PATH (set GODEEP_BIN to point at it).");
        return false;
    }
    // Detached, so the daemon and its tray icon outlive this window, as
    // godeep.exe --tray does on Windows.
    QProcess process;
    process.setProgram(exe);
    process.setArguments({"--tray"});
    process.setStandardInputFile(QProcess::nullDevice());
    process.setStandardOutputFile(QProcess::nullDevice());
    // Its complaints (no tray host, a bad env var) land beside the socket,
    // where the window's error message points.
    const QString dir = QFileInfo(m_socketPath).absolutePath();
    if (QDir().mkpath(dir))
        QFile::setPermissions(dir, QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    process.setStandardErrorFile(dir + "/daemon.log", QIODevice::Append);
    if (!process.startDetached()) {
        *error = tr("Could not start %1: %2").arg(exe, process.errorString());
        return false;
    }
    return true;
}
