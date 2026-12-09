#pragma once

// Protobuf payloads for pkg/hostipc, seen by the rest of the UI as QJson.
// The wire is binary protobuf. QML keeps the snake_case field names.

#include <QByteArray>
#include <QJsonValue>
#include <QString>

namespace hostipc {

QByteArray encodeRequest(const QString &method, const QJsonValue &params);
QByteArray encodeResize(int cols, int rows);

struct DecodedResponse {
    bool ok = false;
    QJsonValue result;
    QString error;
};

// method selects the result message. List results (proc.list and the other
// calls that used to be JSON arrays) come back as a QJsonArray. SQL rows
// come back as arrays of cell arrays.
DecodedResponse decodeResponse(const QString &method, const QByteArray &payload);

// One data frame of ui.listen, telemetry.subscribe or goshare.subscribe.
// Other methods carry raw bytes; this returns a null QJsonValue for those.
QJsonValue decodeData(const QString &method, const QByteArray &payload);

} // namespace hostipc
