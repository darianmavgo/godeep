#pragma once

// One interactive godeep shell over hostipc's tty.open stream. Like the
// Windows client's ShellSession.cs it is line-oriented: the window has an
// input field, each Enter sends a line, and the transcript shows the
// shell's output with terminal escape sequences removed.

#include <QObject>
#include <QPointer>
#include <QStringList>

class HostIpcClient;
class IpcStream;

class ShellSession : public QObject {
    Q_OBJECT
    Q_PROPERTY(QString title READ title NOTIFY changed)
    Q_PROPERTY(QString transcript READ transcript NOTIFY transcriptChanged)
    Q_PROPERTY(int pid READ pid NOTIFY changed)
    Q_PROPERTY(bool exited READ exited NOTIFY changed)

public:
    ShellSession(HostIpcClient *client, int number, QObject *parent = nullptr);

    QString title() const;
    QString transcript() const { return m_transcript; }
    int pid() const { return m_pid; }
    bool exited() const { return m_exited; }

    Q_INVOKABLE void sendLine(const QString &line);
    Q_INVOKABLE void interrupt();
    Q_INVOKABLE void clear();
    Q_INVOKABLE void resize(int cols, int rows);
    // History, as in a terminal: Up and Down in the input field.
    Q_INVOKABLE QString previous();
    Q_INVOKABLE QString next();
    // Tab: asks godeep's completer. completed() carries the new line; a
    // choice of several is printed to the transcript.
    Q_INVOKABLE void complete(const QString &line);
    void close();

    // Output as the transcript shows it: CSI/OSC escapes dropped, carriage
    // returns ignored, backspaces applied to what came before.
    static QString cleanOutput(const QString &existing, const QString &chunk);

signals:
    void changed();
    void transcriptChanged();
    void completed(const QString &line);

private:
    void append(const QString &text);

    HostIpcClient *m_client;
    QPointer<IpcStream> m_stream;
    int m_number;
    int m_pid = 0;
    bool m_exited = false;
    QString m_transcript;
    QStringList m_history;
    int m_historyIndex = 0;
};
