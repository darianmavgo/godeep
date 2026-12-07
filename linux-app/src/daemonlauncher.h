#pragma once

// Finds or starts the user's godeep daemon and connects to it. The Windows
// counterpart is windows-app/src/GoDeep.UI/Bootstrap/DaemonLauncher.cs: try
// the socket, and if nothing answers start `godeep --tray` and keep trying.

#include <QElapsedTimer>
#include <QObject>
#include <QTimer>

class HostIpcClient;

class DaemonLauncher : public QObject {
    Q_OBJECT

public:
    DaemonLauncher(HostIpcClient *client, const QString &socketPath, QObject *parent = nullptr);

    void start();
    bool isSpawning() const { return m_spawned; }

    // The godeep binary: $GODEEP_BIN, then beside godeep-ui, then $PATH.
    static QString daemonExecutable(const QString &appDir);

signals:
    void progress(const QString &message);
    void ready();
    void failed(const QString &error);

private:
    void attempt();
    void onConnectionFailed(const QString &error);
    bool spawnDaemon(QString *error);

    HostIpcClient *m_client;
    QString m_socketPath;
    bool m_spawned = false;
    bool m_active = false;
    QElapsedTimer m_elapsed;
    QTimer m_retry;
    QString m_lastError;
};
