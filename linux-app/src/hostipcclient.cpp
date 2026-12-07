#include "hostipcclient.h"

#include <QDir>
#include <QJsonDocument>
#include <QJsonObject>
#include <QtEndian>
#include <unistd.h>

namespace hostipc {

QByteArray encodeFrame(quint32 streamId, quint8 kind, const QByteArray &payload) {
    QByteArray out(HeaderLength, Qt::Uninitialized);
    qToBigEndian<quint32>(quint32(payload.size()), out.data());
    qToBigEndian<quint32>(streamId, out.data() + 4);
    out[8] = char(kind);
    out.append(payload);
    return out;
}

bool takeFrame(QByteArray &buffer, Frame &frame, QString *error) {
    if (buffer.size() < HeaderLength)
        return false;
    const quint32 length = qFromBigEndian<quint32>(buffer.constData());
    if (length > MaxFrameSize) {
        if (error)
            *error = QStringLiteral("frame of %1 bytes exceeds the %2-byte limit").arg(length).arg(MaxFrameSize);
        return false;
    }
    if (quint32(buffer.size()) < HeaderLength + length)
        return false;
    frame.streamId = qFromBigEndian<quint32>(buffer.constData() + 4);
    frame.kind = quint8(buffer.at(8));
    frame.payload = buffer.mid(HeaderLength, length);
    buffer.remove(0, HeaderLength + length);
    return true;
}

} // namespace hostipc

IpcStream::IpcStream(HostIpcClient *client, quint32 id) : QObject(client), m_client(client), m_id(id) {}

void IpcStream::write(const QByteArray &data) {
    if (!m_closed && m_client && !data.isEmpty())
        m_client->send(m_id, hostipc::Data, data);
}

void IpcStream::resize(int cols, int rows) {
    if (!m_closed && m_client)
        m_client->send(m_id, hostipc::Resize,
                       QJsonDocument(QJsonObject{{"cols", cols}, {"rows", rows}}).toJson(QJsonDocument::Compact));
}

void IpcStream::cancel() {
    if (m_closed)
        return;
    if (m_client)
        m_client->send(m_id, hostipc::Cancel);
    finish();
}

void IpcStream::finish() {
    if (m_closed)
        return;
    m_closed = true;
    if (m_client)
        m_client->m_streams.remove(m_id);
    emit closed();
    deleteLater();
}

HostIpcClient::HostIpcClient(QObject *parent) : QObject(parent) {
    connect(&m_socket, &QLocalSocket::connected, this, &HostIpcClient::connected);
    connect(&m_socket, &QLocalSocket::readyRead, this, &HostIpcClient::onReadyRead);
    connect(&m_socket, &QLocalSocket::disconnected, this, [this] {
        dropAll();
        emit disconnected();
    });
    connect(&m_socket, &QLocalSocket::errorOccurred, this, [this](QLocalSocket::LocalSocketError) {
        if (m_socket.state() != QLocalSocket::ConnectedState)
            emit connectionFailed(m_socket.errorString());
    });
}

// The socket outlives m_streams during destruction (members go in reverse)
// and announces its disconnect from its own destructor; by then there is no
// one left to tell.
HostIpcClient::~HostIpcClient() { m_socket.disconnect(this); }

QString HostIpcClient::defaultSocketPath() {
    const QString runtime = qEnvironmentVariable("XDG_RUNTIME_DIR");
    if (!runtime.isEmpty())
        return runtime + "/godeep/control.sock";
    return QDir::tempPath() + QStringLiteral("/godeep-%1/control.sock").arg(getuid());
}

void HostIpcClient::connectTo(const QString &path) {
    m_buffer.clear();
    m_socket.abort();
    m_socket.connectToServer(path);
}

void HostIpcClient::disconnectFromDaemon() { m_socket.disconnectFromServer(); }

void HostIpcClient::send(quint32 streamId, quint8 kind, const QByteArray &payload) {
    if (m_socket.state() == QLocalSocket::ConnectedState)
        m_socket.write(hostipc::encodeFrame(streamId, kind, payload));
}

IpcStream *HostIpcClient::openStream(const QString &method, const QJsonValue &params) {
    // Client streams are odd, as in pkg/hostipc's Go client.
    const quint32 id = m_nextId;
    m_nextId += 2;
    auto *stream = new IpcStream(this, id);
    m_streams.insert(id, stream);
    QJsonObject request{{"method", method}};
    if (!params.isUndefined() && !params.isNull())
        request.insert("params", params);
    send(id, hostipc::Request, QJsonDocument(request).toJson(QJsonDocument::Compact));
    if (!isConnected()) {
        // Let the caller connect its signals before it hears the stream died.
        QMetaObject::invokeMethod(stream, [stream] {
            emit stream->response(false, {}, QStringLiteral("not connected to godeep"));
            stream->finish();
        }, Qt::QueuedConnection);
    }
    return stream;
}

void HostIpcClient::call(const QString &method, const QJsonValue &params, QObject *context, Callback callback) {
    IpcStream *stream = openStream(method, params);
    auto done = std::make_shared<bool>(false);
    connect(stream, &IpcStream::response, context, [stream, callback, done](bool ok, const QJsonValue &result, const QString &error) {
        if (*done)
            return;
        *done = true;
        callback(ok, result, error);
        stream->finish();
    });
    connect(stream, &IpcStream::closed, context, [callback, done] {
        if (*done)
            return;
        *done = true;
        callback(false, {}, QStringLiteral("connection to godeep closed"));
    });
}

void HostIpcClient::onReadyRead() {
    m_buffer.append(m_socket.readAll());
    hostipc::Frame frame;
    QString error;
    while (hostipc::takeFrame(m_buffer, frame, &error)) {
        QPointer<IpcStream> stream = m_streams.value(frame.streamId);
        if (!stream)
            continue;
        switch (frame.kind) {
        case hostipc::Response: {
            const QJsonObject header = QJsonDocument::fromJson(frame.payload).object();
            emit stream->response(header.value("ok").toBool(), header.value("result"), header.value("error").toString());
            break;
        }
        case hostipc::Data:
            emit stream->data(frame.payload);
            break;
        case hostipc::Close:
            stream->finish();
            break;
        default:
            break;
        }
    }
    if (!error.isEmpty()) {
        // The stream is out of step with the protocol; nothing after this
        // point can be trusted.
        qWarning("godeep-ui: %s", qPrintable(error));
        m_socket.abort();
    }
}

void HostIpcClient::dropAll() {
    const auto streams = m_streams.values();
    m_streams.clear();
    for (const auto &stream : streams)
        if (stream)
            stream->finish();
    m_buffer.clear();
}
