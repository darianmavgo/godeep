#pragma once

// The client half of pkg/hostipc: godeep's framed, multiplexed IPC protocol,
// spoken over the daemon's Unix control socket
// ($XDG_RUNTIME_DIR/godeep/control.sock). The Windows client is
// windows-app/src/GoDeep.UI/Ipc/GoDeepPipeClient.cs; this is the same
// protocol on a QLocalSocket.
//
// Wire format, one frame: [uint32 BE payload length][uint32 BE stream id]
// [uint8 kind][payload]. A client opens a stream with a Request frame whose
// payload is a protobuf RequestHeader; the server answers with one
// Response frame (ResponseHeader) and, for streaming methods, Data frames
// and a final Close. tty, exec and dmesg Data frames are raw bytes. ui.listen,
// telemetry.subscribe and goshare.subscribe Data frames are one protobuf
// message each.

#include <QByteArray>
#include <QHash>
#include <QJsonValue>
#include <QLocalSocket>
#include <QObject>
#include <QPointer>
#include <functional>

namespace hostipc {

enum FrameKind : quint8 {
    Request = 1,
    Response = 2,
    Data = 3,
    Resize = 4,
    Cancel = 5,
    Close = 6,
};

constexpr int HeaderLength = 9;
constexpr quint32 MaxFrameSize = 16u << 20;

struct Frame {
    quint32 streamId = 0;
    quint8 kind = 0;
    QByteArray payload;
};

QByteArray encodeFrame(quint32 streamId, quint8 kind, const QByteArray &payload = {});

// Takes one complete frame off the front of buffer. Returns false when the
// buffer doesn't hold a whole frame yet; sets *error (and returns false) on a
// frame too large to be real, after which the connection is unusable.
bool takeFrame(QByteArray &buffer, Frame &frame, QString *error = nullptr);

} // namespace hostipc

class HostIpcClient;

// One client-opened stream. It deletes itself after it closes.
class IpcStream : public QObject {
    Q_OBJECT

public:
    quint32 id() const { return m_id; }
    QString method() const { return m_method; }
    bool isClosed() const { return m_closed; }

    void write(const QByteArray &data);
    void resize(int cols, int rows);
    // Asks the server to cancel the call; the stream then closes.
    void cancel();

signals:
    void response(bool ok, const QJsonValue &result, const QString &error);
    void data(const QByteArray &chunk);
    void closed();

private:
    friend class HostIpcClient;
    IpcStream(HostIpcClient *client, quint32 id, const QString &method);
    void finish();

    QPointer<HostIpcClient> m_client;
    quint32 m_id;
    QString m_method;
    bool m_closed = false;
};

class HostIpcClient : public QObject {
    Q_OBJECT

public:
    using Callback = std::function<void(bool ok, const QJsonValue &result, const QString &error)>;

    explicit HostIpcClient(QObject *parent = nullptr);
    ~HostIpcClient() override;

    // The daemon's socket, as board/hosted/control_linux.go makes it.
    static QString defaultSocketPath();

    void connectTo(const QString &path);
    void disconnectFromDaemon();
    bool isConnected() const { return m_socket.state() == QLocalSocket::ConnectedState; }

    // A streaming call (tty.open, exec.run, dmesg.subscribe, ui.listen).
    IpcStream *openStream(const QString &method, const QJsonValue &params = {});
    // A unary call: callback runs once, with the response (or the error that
    // ended the connection). context guards it: no callback after context dies.
    void call(const QString &method, const QJsonValue &params, QObject *context, Callback callback);

signals:
    void connected();
    void disconnected();
    void connectionFailed(const QString &error);

private:
    friend class IpcStream;
    void send(quint32 streamId, quint8 kind, const QByteArray &payload = {});
    void onReadyRead();
    void dropAll();

    QLocalSocket m_socket;
    QByteArray m_buffer;
    quint32 m_nextId = 1;
    QHash<quint32, QPointer<IpcStream>> m_streams;
};
