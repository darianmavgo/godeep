#pragma once

// The window's state: the connection to the godeep daemon and what each
// page shows. Pages are named as in hostipc.UIEvent: hub, shell, procs, logs.

#include <QObject>
#include <QPointer>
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

    static bool isPage(const QString &page);

signals:
    void statusChanged();
    void pageChanged();
    void pingChanged();
    void catalogChanged();
    void processesChanged();
    void kernelLogChanged();
    void shellsChanged();
    // The tray asked for this window: raise it.
    void activateRequested();
    // Another godeep-ui owns the tray link; this one should quit.
    void handedOff();

private:
    void setStatus(const QString &status, bool connected, const QString &failure = {});
    void onReady();
    void listenForTray();
    void followKernelLog();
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
};
