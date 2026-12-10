#pragma once

// The window's state: the connection to the godeep daemon and what each
// page shows. Pages are named as in hostipc.UIEvent: hub, shell, procs, logs, focus.

#include <QObject>
#include <QPointer>
#include <QStringList>
#include <QTimer>
#include <QVariantList>
#include <QVariantMap>

#include "hostipcclient.h"

class DaemonLauncher;
class ShellSession;

class Backend : public QObject {
    Q_OBJECT
    Q_PROPERTY(QString status READ status NOTIFY statusChanged)
    Q_PROPERTY(bool connected READ connected NOTIFY statusChanged)
    Q_PROPERTY(QString failure READ failure NOTIFY statusChanged)
    // False only while deciding whether another window already owns the
    // tray link, so a second launch never flashes an empty window.
    Q_PROPERTY(bool windowWanted READ windowWanted NOTIFY statusChanged)
    Q_PROPERTY(QString page READ page WRITE setPage NOTIFY pageChanged)
    Q_PROPERTY(QVariantMap ping READ ping NOTIFY pingChanged)
    Q_PROPERTY(QVariantMap catalog READ catalog NOTIFY catalogChanged)
    Q_PROPERTY(QVariantList processes READ processes NOTIFY processesChanged)
    Q_PROPERTY(QString kernelLog READ kernelLog NOTIFY kernelLogChanged)
    Q_PROPERTY(QList<QObject *> shells READ shells NOTIFY shellsChanged)
    // Focus page: focus.status, the quick-block sites (ui_targets'
    // focus_presets) and the result of the last change.
    Q_PROPERTY(QVariantMap focus READ focus NOTIFY focusChanged)
    Q_PROPERTY(QStringList focusPresets READ focusPresets NOTIFY focusChanged)
    Q_PROPERTY(QString focusMessage READ focusMessage NOTIFY focusChanged)
    Q_PROPERTY(bool focusError READ focusError NOTIFY focusChanged)
    // Live daemon vitals (telemetry.subscribe), as {label, value} pills.
    Q_PROPERTY(QVariantList vitals READ vitals NOTIFY telemetryChanged)
    // Goroutines of the process the Processes page has selected.
    Q_PROPERTY(QVariantList goroutines READ goroutines NOTIFY goroutinesChanged)

public:
    explicit Backend(const QString &socketPath = {}, QObject *parent = nullptr);
    ~Backend() override;

    QString status() const { return m_status; }
    bool connected() const { return m_connected; }
    QString failure() const { return m_failure; }
    bool windowWanted() const { return m_windowWanted; }
    QString page() const { return m_page; }
    void setPage(const QString &page);
    QVariantMap ping() const { return m_ping; }
    QVariantMap catalog() const { return m_catalog; }
    QVariantList processes() const { return m_processes; }
    QString kernelLog() const { return m_kernelLog; }
    QList<QObject *> shells() const;
    QVariantMap focus() const { return m_focus; }
    QStringList focusPresets() const;
    QString focusMessage() const { return m_focusMessage; }
    bool focusError() const { return m_focusError; }
    QVariantList vitals() const;
    QVariantList goroutines() const { return m_goroutines; }

    // Connects, starting the daemon if needed. If another godeep-ui already
    // listens for the tray, hands it initialPage and emits handedOff().
    void start(const QString &initialPage);

    Q_INVOKABLE void retry();
    Q_INVOKABLE void refreshCatalog();
    Q_INVOKABLE void refreshProcesses();
    Q_INVOKABLE void killProcess(int pid);
    Q_INVOKABLE QObject *newShell();
    Q_INVOKABLE void closeShell(QObject *shell);
    Q_INVOKABLE void clearKernelLog();
    Q_INVOKABLE void shutdownDaemon();
    Q_INVOKABLE void refreshFocus();
    // action: block, unblock, allow, unallow, start, stop. sites may hold
    // one site or many ("cnn.com, foxnews.com", URLs); godeep splits them.
    Q_INVOKABLE void focusAction(const QString &action, const QString &sites, const QString &spec = {});
    // pid <= 0 clears the goroutine list.
    Q_INVOKABLE void refreshGoroutines(int pid);

    // This build's column of ui_targets: linux_amd64 or linux_arm64.
    static QString uiTarget();
    // "Blocked cnn.com, x.com · refused localhost: …" from a focus.action result.
    static QString focusSummary(const QString &action, const QJsonObject &result);

    static bool isPage(const QString &page);

    static QString formatUptime(qint64 ms);
    static QString formatBytes(qulonglong n);

    // The daemon link, for views (viewhost.h).
    HostIpcClient *client() { return &m_client; }

signals:
    void statusChanged();
    void pageChanged();
    void pingChanged();
    void catalogChanged();
    void processesChanged();
    void kernelLogChanged();
    void shellsChanged();
    void focusChanged();
    void telemetryChanged();
    void goroutinesChanged();
    // The tray asked for this window: raise it.
    void activateRequested();
    // Another godeep-ui owns the tray link; this one should quit.
    void handedOff();

private:
    void setStatus(const QString &status, bool connected, const QString &failure = {});
    void onReady();
    void listenForTray();
    void followKernelLog();
    void followTelemetry();
    void raiseWithHyprland();

    QString m_socketPath;
    HostIpcClient m_client;
    DaemonLauncher *m_launcher;
    QString m_initialPage;
    bool m_handOffChecked = false;
    QString m_status;
    bool m_connected = false;
    bool m_windowWanted = false;
    QString m_failure;
    QString m_page = "hub";
    QVariantMap m_ping;
    QVariantMap m_catalog;
    QVariantList m_processes;
    QString m_kernelLog;
    QList<QPointer<ShellSession>> m_shells;
    int m_nextShell = 1;
    QTimer m_procTimer;
    QVariantMap m_focus;
    QStringList m_presets;
    QString m_focusMessage;
    bool m_focusError = false;
    QVariantMap m_telemetry;
    QVariantList m_goroutines;
    int m_goroutinePid = 0;
};
