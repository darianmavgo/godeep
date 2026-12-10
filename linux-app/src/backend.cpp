#include "backend.h"

#include "daemonlauncher.h"
#include "pbjson.h"
#include "shellsession.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QProcess>
#include <QStandardPaths>
#include <QSysInfo>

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
    return page == "hub" || page == "shell" || page == "files" || page == "procs" || page == "devices" || page == "logs" || page == "focus" || page == "notes";
}

void Backend::setPage(const QString &page) {
    if (!isPage(page) || page == m_page)
        return;
    m_page = page;
    emit pageChanged();
    if (m_page == "procs" && m_connected)
        refreshProcesses();
    if (m_page == "focus" && m_connected)
        refreshFocus();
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
        followTelemetry();
        refreshProcesses();
        refreshFocus();
        m_procTimer.start();
        if (m_shells.isEmpty())
            newShell();
    });
}

void Backend::listenForTray() {
    IpcStream *stream = m_client.openStream("ui.listen");
    connect(stream, &IpcStream::data, this, [this](const QByteArray &chunk) {
        // One UIEvent protobuf message per frame.
        const QJsonObject ev = hostipc::decodeData(QStringLiteral("ui.listen"), chunk).toObject();
        if (ev.isEmpty())
            return;
        setPage(ev.value("page").toString());
        emit activateRequested();
        raiseWithHyprland();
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
        if (m_goroutinePid > 0)
            refreshGoroutines(m_goroutinePid);
    });
}

void Backend::refreshGoroutines(int pid) {
    m_goroutinePid = pid;
    if (!m_connected || pid <= 0) {
        if (!m_goroutines.isEmpty()) {
            m_goroutines.clear();
            emit goroutinesChanged();
        }
        return;
    }
    m_client.call("proc.goroutines", QJsonObject{{"pid", pid}}, this, [this, pid](bool ok, const QJsonValue &result, const QString &) {
        if (!ok || pid != m_goroutinePid)
            return;
        // pbjson unwraps GoroutineList to the repeated field, same as proc.list.
        m_goroutines = result.toArray().toVariantList();
        emit goroutinesChanged();
    });
}

QString Backend::formatUptime(qint64 ms) {
    if (ms < 0)
        ms = 0;
    const qint64 s = ms / 1000;
    const qint64 h = s / 3600;
    const qint64 m = (s % 3600) / 60;
    const qint64 sec = s % 60;
    if (h > 0)
        return QStringLiteral("%1h %2m").arg(h).arg(m);
    if (m > 0)
        return QStringLiteral("%1m %2s").arg(m).arg(sec);
    return QStringLiteral("%1s").arg(sec);
}

QString Backend::formatBytes(qulonglong n) {
    const double v = double(n);
    if (n < 1024)
        return QString::number(n) + QStringLiteral(" B");
    if (n < 1024ull * 1024)
        return QString::number(v / 1024, 'f', n < 10 * 1024 ? 1 : 0) + QStringLiteral(" KiB");
    if (n < 1024ull * 1024 * 1024)
        return QString::number(v / (1024 * 1024), 'f', 1) + QStringLiteral(" MiB");
    return QString::number(v / (1024.0 * 1024 * 1024), 'f', 2) + QStringLiteral(" GiB");
}

QVariantList Backend::vitals() const {
    if (m_telemetry.isEmpty())
        return {};
    const auto item = [](const QString &label, const QString &value) {
        return QVariantMap{{QStringLiteral("label"), label}, {QStringLiteral("value"), value}};
    };
    QVariantList out{
        item(tr("Up"), formatUptime(m_telemetry.value("uptime_ms").toLongLong())),
        item(tr("Procs"), QString::number(m_telemetry.value("proc_count").toInt())),
        item(tr("Goroutines"), QString::number(m_telemetry.value("goroutines").toULongLong())),
        item(tr("Heap"), formatBytes(m_telemetry.value("heap_bytes").toULongLong())),
        item(tr("Focus"), m_telemetry.value("focus_active").toBool() ? tr("on") : tr("off")),
    };
    const int peers = m_telemetry.value("goshare_peers").toInt();
    if (peers > 0)
        out << item(tr("Peers"), QString::number(peers));
    return out;
}

void Backend::followTelemetry() {
    IpcStream *stream = m_client.openStream("telemetry.subscribe", QJsonObject{{"interval_ms", 1000}});
    connect(stream, &IpcStream::data, this, [this](const QByteArray &chunk) {
        const QJsonObject snap = hostipc::decodeData(QStringLiteral("telemetry.subscribe"), chunk).toObject();
        if (snap.isEmpty())
            return;
        m_telemetry = snap.toVariantMap();
        emit telemetryChanged();
    });
}

void Backend::killProcess(int pid) {
    m_client.call("proc.kill", QJsonObject{{"pid", pid}}, this, [this, pid](bool ok, const QJsonValue &, const QString &error) {
        if (!ok)
            setStatus(m_status, m_connected, tr("Could not stop pid %1: %2").arg(pid).arg(error));
        refreshProcesses();
    });
}

QString Backend::uiTarget() {
    const QString arch = QSysInfo::currentCpuArchitecture();
    return arch == "arm64" ? QStringLiteral("linux_arm64") : QStringLiteral("linux_amd64");
}

QStringList Backend::focusPresets() const {
    // Sites already blocked aren't offered again.
    const QStringList blocked = m_focus.value("blocked_hosts").toStringList();
    QStringList out;
    for (const QString &s : m_presets)
        if (!blocked.contains(s))
            out << s;
    return out;
}

QString Backend::focusSummary(const QString &action, const QJsonObject &result) {
    static const QHash<QString, QString> verbs{
        {"block", QStringLiteral("Blocked")}, {"unblock", QStringLiteral("Unblocked")},
        {"allow", QStringLiteral("Allowed")}, {"unallow", QStringLiteral("Removed from allow list")}};
    QStringList parts;
    QStringList changed, rejected;
    for (const QJsonValue &v : result.value("changed").toArray())
        changed << v.toString();
    for (const QJsonValue &v : result.value("rejected").toArray())
        rejected << v.toString();
    if (!changed.isEmpty())
        parts << verbs.value(action, action) + " " + changed.join(", ");
    if (!rejected.isEmpty())
        parts << "refused " + rejected.join("; ");
    if (!result.value("sync_note").toString().isEmpty())
        parts << result.value("sync_note").toString();
    return parts.join(QStringLiteral(" · "));
}

void Backend::refreshFocus() {
    if (!m_client.isConnected())
        return;
    m_client.call("focus.status", {}, this, [this](bool ok, const QJsonValue &result, const QString &) {
        if (!ok)
            return;
        m_focus = result.toObject().toVariantMap();
        emit focusChanged();
    });
    m_client.call("ui.target", QJsonObject{{"target", uiTarget()}}, this, [this](bool ok, const QJsonValue &result, const QString &) {
        if (!ok)
            return; // an older godeep without ui.target: no presets
        m_presets.clear();
        const QString list = result.toObject().value("fields").toObject().value("focus_presets").toString();
        for (const QString &s : list.split(',', Qt::SkipEmptyParts))
            if (!s.trimmed().isEmpty())
                m_presets << s.trimmed();
        emit focusChanged();
    });
}

void Backend::focusAction(const QString &action, const QString &sites, const QString &spec) {
    QJsonObject p{{"action", action}};
    if (!sites.trimmed().isEmpty())
        p.insert("hosts", QJsonArray{sites.trimmed()});
    if (!spec.trimmed().isEmpty())
        p.insert("spec", spec.trimmed());
    m_client.call("focus.action", p, this, [this, action](bool ok, const QJsonValue &result, const QString &error) {
        if (!ok) {
            m_focusMessage = error;
            m_focusError = true;
            emit focusChanged();
            return;
        }
        m_focus = result.toObject().toVariantMap();
        m_focusMessage = focusSummary(action, result.toObject());
        m_focusError = false;
        emit focusChanged();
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
