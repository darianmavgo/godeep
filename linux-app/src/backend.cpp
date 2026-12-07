#include "backend.h"

#include "daemonlauncher.h"
#include "shellsession.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QProcess>
#include <QStandardPaths>

// The kernel log view keeps the newest output, like the shell transcript.
static constexpr int LogLimit = 512000;
static constexpr int LogKeep = 400000;

Backend::Backend(const QString &socketPath, QObject *parent)
    : QObject(parent),
      m_socketPath(socketPath.isEmpty() ? HostIpcClient::defaultSocketPath() : socketPath),
      m_launcher(new DaemonLauncher(&m_client, m_socketPath, this)) {
    connect(m_launcher, &DaemonLauncher::progress, this, [this](const QString &m) {
        // Starting the daemon means no window was listening to it.
        if (m_launcher->isSpawning())
            m_windowWanted = true;
        setStatus(m, false);
    });
    connect(m_launcher, &DaemonLauncher::failed, this, [this](const QString &e) {
        setStatus(tr("Not connected"), false, e);
    });
    connect(m_launcher, &DaemonLauncher::ready, this, &Backend::onReady);
    connect(&m_client, &HostIpcClient::disconnected, this, [this] {
        m_procTimer.stop();
        setStatus(tr("Disconnected"), false,
                  tr("The godeep daemon went away (quit from the tray, or it stopped). Retry starts it again."));
    });
    m_procTimer.setInterval(1000);
    connect(&m_procTimer, &QTimer::timeout, this, &Backend::refreshProcesses);
}

Backend::~Backend() {
    for (const auto &shell : m_shells)
        if (shell)
            shell->close();
}

bool Backend::isPage(const QString &page) {
    return page == "hub" || page == "shell" || page == "procs" || page == "logs";
}

void Backend::setPage(const QString &page) {
    if (!isPage(page) || page == m_page)
        return;
    m_page = page;
    emit pageChanged();
    if (m_page == "procs" && m_connected)
        refreshProcesses();
}

QList<QObject *> Backend::shells() const {
    QList<QObject *> out;
    for (const auto &shell : m_shells)
        if (shell)
            out << shell.data();
    return out;
}

void Backend::setStatus(const QString &status, bool connected, const QString &failure) {
    if (connected || !failure.isEmpty())
        m_windowWanted = true;
    m_status = status;
    m_connected = connected;
    m_failure = failure;
    emit statusChanged();
}

void Backend::start(const QString &initialPage) {
    m_initialPage = isPage(initialPage) ? initialPage : QString();
    if (!m_initialPage.isEmpty())
        setPage(m_initialPage);
    m_launcher->start();
}

void Backend::retry() { m_launcher->start(); }

void Backend::onReady() {
    m_client.call("daemon.ping", {}, this, [this](bool ok, const QJsonValue &result, const QString &error) {
        if (!ok) {
            setStatus(tr("Not connected"), false, error);
            return;
        }
        m_ping = result.toObject().toVariantMap();
        emit pingChanged();
        // A window is already listening for the tray: give it our page and
        // step aside, so the launcher never opens a second GoDeep window.
        if (!m_handOffChecked && m_ping.value("ui_connected").toBool()) {
            m_handOffChecked = true;
            const QJsonObject event{{"event", m_initialPage.isEmpty() ? "activate" : "open_page"}, {"page", m_initialPage}};
            m_client.call("ui.activate", event, this, [this](bool ok, const QJsonValue &result, const QString &) {
                if (ok && result.toObject().value("handled").toBool())
                    emit handedOff();
                else
                    onReady();
            });
            return;
        }
        m_handOffChecked = true;
        setStatus(tr("Connected to godeep %1 (pid %2)").arg(m_ping.value("version").toString()).arg(m_ping.value("host_pid").toInt()), true);
        listenForTray();
        refreshCatalog();
        followKernelLog();
        refreshProcesses();
        m_procTimer.start();
        if (m_shells.isEmpty())
            newShell();
    });
}

void Backend::listenForTray() {
    IpcStream *stream = m_client.openStream("ui.listen");
    connect(stream, &IpcStream::data, this, [this](const QByteArray &chunk) {
        // One JSON object per line: {"event": "activate"|"open_page", "page": ...}
        for (const QByteArray &line : chunk.split('\n')) {
            const QJsonObject ev = QJsonDocument::fromJson(line).object();
            if (ev.isEmpty())
                continue;
            setPage(ev.value("page").toString());
            emit activateRequested();
            raiseWithHyprland();
        }
    });
}

// Wayland lets no window take focus on its own, and the tray click that
// asked for this one carries no activation token to pass on. On Hyprland,
// ask the compositor directly.
void Backend::raiseWithHyprland() {
    if (qEnvironmentVariableIsEmpty("HYPRLAND_INSTANCE_SIGNATURE"))
        return;
    const QString hyprctl = QStandardPaths::findExecutable("hyprctl");
    if (!hyprctl.isEmpty())
        QProcess::startDetached(hyprctl, {"dispatch", "focuswindow", "class:^(godeep)$"});
}

void Backend::refreshCatalog() {
    m_client.call("catalog.get", {}, this, [this](bool ok, const QJsonValue &result, const QString &error) {
        if (!ok) {
            setStatus(m_status, m_connected, tr("catalog.get: %1").arg(error));
            return;
        }
        m_catalog = result.toObject().toVariantMap();
        emit catalogChanged();
    });
}

void Backend::refreshProcesses() {
    if (!m_connected || m_page != "procs")
        return;
    m_client.call("proc.list", {}, this, [this](bool ok, const QJsonValue &result, const QString &) {
        if (!ok)
            return;
        m_processes = result.toArray().toVariantList();
        emit processesChanged();
    });
}

void Backend::killProcess(int pid) {
    m_client.call("proc.kill", QJsonObject{{"pid", pid}}, this, [this, pid](bool ok, const QJsonValue &, const QString &error) {
        if (!ok)
            setStatus(m_status, m_connected, tr("Could not stop pid %1: %2").arg(pid).arg(error));
        refreshProcesses();
    });
}

void Backend::followKernelLog() {
    IpcStream *stream = m_client.openStream("dmesg.subscribe");
    connect(stream, &IpcStream::data, this, [this](const QByteArray &chunk) {
        m_kernelLog = ShellSession::cleanOutput(m_kernelLog, QString::fromUtf8(chunk));
        if (m_kernelLog.size() > LogLimit)
            m_kernelLog.remove(0, m_kernelLog.size() - LogKeep);
        emit kernelLogChanged();
    });
}

void Backend::clearKernelLog() {
    m_kernelLog.clear();
    emit kernelLogChanged();
}

QObject *Backend::newShell() {
    auto *shell = new ShellSession(&m_client, m_nextShell++, this);
    m_shells.append(shell);
    emit shellsChanged();
    return shell;
}

void Backend::closeShell(QObject *object) {
    auto *shell = qobject_cast<ShellSession *>(object);
    if (!shell)
        return;
    m_shells.removeAll(shell);
    shell->close();
    shell->deleteLater();
    emit shellsChanged();
}

void Backend::shutdownDaemon() {
    m_client.call("daemon.shutdown", {}, this, [](bool, const QJsonValue &, const QString &) {});
}
