#include "pbjson.h"

#include "hostipc.pb.h"

#include <QHash>
#include <QJsonArray>
#include <QJsonObject>

#include <google/protobuf/descriptor.h>
#include <google/protobuf/message.h>

#include <memory>
#include <string>
#include <string_view>

namespace hostipc {
namespace {

using google::protobuf::Descriptor;
using google::protobuf::FieldDescriptor;
using google::protobuf::Message;
using google::protobuf::MessageFactory;
using google::protobuf::Reflection;

struct Method {
    const char *params = nullptr; // protobuf message name, or null
    const char *result = nullptr;
    const char *data = nullptr; // FrameData message, or null when the bytes are raw
};

const Method *lookup(const QString &method) {
    static const QHash<QString, Method> table = {
        {"daemon.ping", {nullptr, "PingResult", nullptr}},
        {"daemon.shutdown", {nullptr, "ShutdownResult", nullptr}},
        {"ui.activate", {"UIEvent", "HandledResult", nullptr}},
        {"ui.listen", {nullptr, "Subscribed", "UIEvent"}},
        {"catalog.get", {nullptr, "CatalogResult", nullptr}},
        {"ui.target", {"UITargetParams", "UITargetResult", nullptr}},
        {"exec.run", {"ExecParams", "ExecResult", nullptr}},
        {"tty.open", {"TTYOpenParams", "TTYOpenResult", nullptr}},
        {"tty.complete", {"CompleteParams", "CompleteResult", nullptr}},
        {"proc.list", {nullptr, "ProcList", nullptr}},
        {"proc.goroutines", {"GoroutineQuery", "GoroutineList", nullptr}},
        {"proc.kill", {"KillParams", "KilledResult", nullptr}},
        {"vfs.volumes", {nullptr, "VolumeList", nullptr}},
        {"vfs.readdir", {"VFSPathParams", "VFSDir", nullptr}},
        {"vfs.read", {"VFSPathParams", "VFSReadResult", nullptr}},
        {"vfs.write", {"VFSWriteParams", nullptr, nullptr}},
        {"vfs.mkdir", {"VFSPathParams", nullptr, nullptr}},
        {"vfs.remove", {"VFSPathParams", nullptr, nullptr}},
        {"sql.tables", {"SQLTablesParams", "SQLTableList", nullptr}},
        {"sql.query", {"SQLQueryParams", "SQLQueryResult", nullptr}},
        {"focus.status", {nullptr, "FocusStatusResult", nullptr}},
        {"focus.hosts", {nullptr, "FocusHostsResult", nullptr}},
        {"focus.action", {"FocusActionParams", "FocusStatusResult", nullptr}},
        {"settings.namespaces", {nullptr, "NamespaceList", nullptr}},
        {"settings.list", {"NamespaceQuery", "SettingsList", nullptr}},
        {"settings.set", {"SettingsMutateParams", nullptr, nullptr}},
        {"settings.delete", {"SettingsMutateParams", nullptr, nullptr}},
        {"telemetry.subscribe", {"TelemetryQuery", "Subscribed", "TelemetrySnapshot"}},
        {"dmesg.subscribe", {nullptr, "Subscribed", nullptr}},
        {"goshare.status", {nullptr, "GoShareStatusResult", nullptr}},
        {"goshare.subscribe", {nullptr, "Subscribed", "GoShareEventDTO"}},
        {"goshare.scan", {nullptr, "GoShareStatusResult", nullptr}},
        {"goshare.send", {"GoShareSendParams", "GoShareTransferDTO", nullptr}},
        {"goshare.respond", {"GoShareRespondParams", "OKResult", nullptr}},
        {"goshare.untrust", {"GoShareUntrustParams", "OKResult", nullptr}},
        {"goshare.config", {"GoShareConfigParams", "GoShareStatusResult", nullptr}},
        {"ui.view", {"UIViewParams", "Subscribed", "UIViewFrame"}},
        {"ui.input", {"UIInputParams", "UIInputResult", nullptr}},
    };
    auto it = table.constFind(method);
    return it == table.constEnd() ? nullptr : &it.value();
}

const Descriptor *messageType(const char *name) {
    if (!name)
        return nullptr;
    // Referencing a generated descriptor keeps hostipc.pb.o linked in.
    (void)godeep::hostipc::RequestHeader::descriptor();
    const std::string full = std::string("godeep.hostipc.") + name;
    return google::protobuf::DescriptorPool::generated_pool()->FindMessageTypeByName(full);
}

std::unique_ptr<Message> newMessage(const Descriptor *type) {
    const Message *proto = MessageFactory::generated_factory()->GetPrototype(type);
    return std::unique_ptr<Message>(proto->New());
}

QString qview(std::string_view s) { return QString::fromUtf8(s.data(), int(s.size())); }

qint64 asInt(const QJsonValue &v) {
    if (v.isString())
        return v.toString().toLongLong();
    return v.toVariant().toLongLong();
}

quint64 asUInt(const QJsonValue &v) {
    if (v.isString())
        return v.toString().toULongLong();
    return v.toVariant().toULongLong();
}

double asDouble(const QJsonValue &v) {
    if (v.isString())
        return v.toString().toDouble();
    return v.toDouble();
}

bool asBool(const QJsonValue &v) {
    if (v.isBool())
        return v.toBool();
    if (v.isDouble())
        return v.toDouble() != 0;
    return v.toString() == QLatin1String("true");
}

void fill(Message *msg, const QJsonObject &obj);

void setScalar(Message *msg, const Reflection *ref, const FieldDescriptor *field, const QJsonValue &v, bool repeated) {
    switch (field->cpp_type()) {
    case FieldDescriptor::CPPTYPE_INT32:
        repeated ? ref->AddInt32(msg, field, int32_t(asInt(v))) : ref->SetInt32(msg, field, int32_t(asInt(v)));
        break;
    case FieldDescriptor::CPPTYPE_INT64:
        repeated ? ref->AddInt64(msg, field, asInt(v)) : ref->SetInt64(msg, field, asInt(v));
        break;
    case FieldDescriptor::CPPTYPE_UINT32:
        repeated ? ref->AddUInt32(msg, field, uint32_t(asUInt(v))) : ref->SetUInt32(msg, field, uint32_t(asUInt(v)));
        break;
    case FieldDescriptor::CPPTYPE_UINT64:
        repeated ? ref->AddUInt64(msg, field, asUInt(v)) : ref->SetUInt64(msg, field, asUInt(v));
        break;
    case FieldDescriptor::CPPTYPE_DOUBLE:
        repeated ? ref->AddDouble(msg, field, asDouble(v)) : ref->SetDouble(msg, field, asDouble(v));
        break;
    case FieldDescriptor::CPPTYPE_FLOAT:
        repeated ? ref->AddFloat(msg, field, float(asDouble(v))) : ref->SetFloat(msg, field, float(asDouble(v)));
        break;
    case FieldDescriptor::CPPTYPE_BOOL:
        repeated ? ref->AddBool(msg, field, asBool(v)) : ref->SetBool(msg, field, asBool(v));
        break;
    case FieldDescriptor::CPPTYPE_STRING:
        repeated ? ref->AddString(msg, field, v.toString().toStdString()) : ref->SetString(msg, field, v.toString().toStdString());
        break;
    case FieldDescriptor::CPPTYPE_ENUM: {
        const auto *ev = field->enum_type()->FindValueByName(v.toString().toStdString());
        if (!ev && v.isDouble())
            ev = field->enum_type()->FindValueByNumber(int(v.toDouble()));
        if (ev)
            repeated ? ref->AddEnum(msg, field, ev) : ref->SetEnum(msg, field, ev);
        break;
    }
    case FieldDescriptor::CPPTYPE_MESSAGE:
        break;
    }
}

void addMap(Message *msg, const Reflection *ref, const FieldDescriptor *field, const QJsonObject &obj) {
    const Descriptor *entry = field->message_type();
    const FieldDescriptor *key = entry->map_key();
    const FieldDescriptor *val = entry->map_value();
    for (auto it = obj.begin(); it != obj.end(); ++it) {
        Message *e = ref->AddMessage(msg, field);
        setScalar(e, e->GetReflection(), key, QJsonValue(it.key()), false);
        if (val->cpp_type() == FieldDescriptor::CPPTYPE_MESSAGE)
            fill(e->GetReflection()->MutableMessage(e, val), it.value().toObject());
        else
            setScalar(e, e->GetReflection(), val, it.value(), false);
    }
}

void fill(Message *msg, const QJsonObject &obj) {
    const Descriptor *desc = msg->GetDescriptor();
    const Reflection *ref = msg->GetReflection();
    for (auto it = obj.begin(); it != obj.end(); ++it) {
        if (it.value().isNull() || it.value().isUndefined())
            continue;
        const FieldDescriptor *field = desc->FindFieldByName(it.key().toStdString());
        if (!field)
            continue;
        if (field->is_map()) {
            addMap(msg, ref, field, it.value().toObject());
            continue;
        }
        if (field->is_repeated()) {
            for (const QJsonValue &el : it.value().toArray()) {
                if (field->cpp_type() == FieldDescriptor::CPPTYPE_MESSAGE)
                    fill(ref->AddMessage(msg, field), el.toObject());
                else
                    setScalar(msg, ref, field, el, true);
            }
            continue;
        }
        if (field->cpp_type() == FieldDescriptor::CPPTYPE_MESSAGE)
            fill(ref->MutableMessage(msg, field), it.value().toObject());
        else
            setScalar(msg, ref, field, it.value(), false);
    }
}

QJsonValue scalarJson(const Message &msg, const Reflection *ref, const FieldDescriptor *field, int index, bool repeated) {
    switch (field->cpp_type()) {
    case FieldDescriptor::CPPTYPE_INT32:
        return repeated ? ref->GetRepeatedInt32(msg, field, index) : ref->GetInt32(msg, field);
    case FieldDescriptor::CPPTYPE_INT64:
        return double(repeated ? ref->GetRepeatedInt64(msg, field, index) : ref->GetInt64(msg, field));
    case FieldDescriptor::CPPTYPE_UINT32:
        return double(repeated ? ref->GetRepeatedUInt32(msg, field, index) : ref->GetUInt32(msg, field));
    case FieldDescriptor::CPPTYPE_UINT64:
        return double(repeated ? ref->GetRepeatedUInt64(msg, field, index) : ref->GetUInt64(msg, field));
    case FieldDescriptor::CPPTYPE_DOUBLE:
        return repeated ? ref->GetRepeatedDouble(msg, field, index) : ref->GetDouble(msg, field);
    case FieldDescriptor::CPPTYPE_FLOAT:
        return double(repeated ? ref->GetRepeatedFloat(msg, field, index) : ref->GetFloat(msg, field));
    case FieldDescriptor::CPPTYPE_BOOL:
        return repeated ? ref->GetRepeatedBool(msg, field, index) : ref->GetBool(msg, field);
    case FieldDescriptor::CPPTYPE_STRING:
        return QString::fromStdString(repeated ? ref->GetRepeatedString(msg, field, index) : ref->GetString(msg, field));
    case FieldDescriptor::CPPTYPE_ENUM: {
        const int n = repeated ? ref->GetRepeatedEnumValue(msg, field, index) : ref->GetEnumValue(msg, field);
        if (const auto *ev = field->enum_type()->FindValueByNumber(n))
            return qview(ev->name());
        return QString::number(n);
    }
    case FieldDescriptor::CPPTYPE_MESSAGE:
        return {};
    }
    return {};
}

QJsonValue toJson(const Message &msg, bool top);

QJsonValue repeatedJson(const Message &msg, const FieldDescriptor *field) {
    const Reflection *ref = msg.GetReflection();
    QJsonArray arr;
    const int n = ref->FieldSize(msg, field);
    for (int i = 0; i < n; ++i) {
        if (field->cpp_type() == FieldDescriptor::CPPTYPE_MESSAGE)
            arr.append(toJson(ref->GetRepeatedMessage(msg, field, i), false));
        else
            arr.append(scalarJson(msg, ref, field, i, true));
    }
    return arr;
}

// A list RPC used to return a JSON array. The protobuf root is a wrapper
// with one repeated field; QML still wants the array.
const char *unwrapField(std::string_view name) {
    if (name == "ProcList")
        return "procs";
    if (name == "GoroutineList")
        return "goroutines";
    if (name == "VolumeList")
        return "volumes";
    if (name == "VFSDir")
        return "entries";
    if (name == "SQLTableList")
        return "tables";
    if (name == "NamespaceList")
        return "namespaces";
    if (name == "SettingsList")
        return "items";
    return nullptr;
}

QJsonValue toJson(const Message &msg, bool top) {
    const Descriptor *desc = msg.GetDescriptor();
    const Reflection *ref = msg.GetReflection();
    // SQL rows were arrays of cells. StringRow exists only to hold that list.
    if (desc->name() == "StringRow")
        return repeatedJson(msg, desc->FindFieldByName("cells"));
    if (top) {
        if (const char *name = unwrapField(desc->name()))
            return repeatedJson(msg, desc->FindFieldByName(name));
    }
    QJsonObject obj;
    for (int i = 0; i < desc->field_count(); ++i) {
        const FieldDescriptor *field = desc->field(i);
        const QString key = qview(field->name());
        if (field->is_map()) {
            QJsonObject map;
            const int n = ref->FieldSize(msg, field);
            const Descriptor *entry = field->message_type();
            const FieldDescriptor *kf = entry->map_key();
            const FieldDescriptor *vf = entry->map_value();
            for (int e = 0; e < n; ++e) {
                const Message &ent = ref->GetRepeatedMessage(msg, field, e);
                const Reflection *er = ent.GetReflection();
                const QString k = qview(er->GetString(ent, kf));
                if (vf->cpp_type() == FieldDescriptor::CPPTYPE_MESSAGE)
                    map.insert(k, toJson(er->GetMessage(ent, vf), false));
                else
                    map.insert(k, scalarJson(ent, er, vf, 0, false));
            }
            obj.insert(key, map);
            continue;
        }
        if (field->is_repeated()) {
            obj.insert(key, repeatedJson(msg, field));
            continue;
        }
        if (field->cpp_type() == FieldDescriptor::CPPTYPE_MESSAGE) {
            if (ref->HasField(msg, field))
                obj.insert(key, toJson(ref->GetMessage(msg, field), false));
            continue;
        }
        // proto3 optional stays absent until the server set it.
        if (field->has_presence() && !ref->HasField(msg, field))
            continue;
        obj.insert(key, scalarJson(msg, ref, field, 0, false));
    }
    return obj;
}

QJsonValue messageJson(const char *typeName, const std::string &bytes, bool top) {
    const Descriptor *type = messageType(typeName);
    if (!type)
        return {};
    std::unique_ptr<Message> msg = newMessage(type);
    if (!bytes.empty() && !msg->ParseFromString(bytes))
        return {};
    return toJson(*msg, top);
}

} // namespace

QByteArray encodeRequest(const QString &method, const QJsonValue &params) {
    godeep::hostipc::RequestHeader header;
    header.set_method(method.toStdString());
    if (const Method *m = lookup(method)) {
        if (const Descriptor *type = messageType(m->params)) {
            if (params.isObject() && !params.toObject().isEmpty()) {
                std::unique_ptr<Message> msg = newMessage(type);
                fill(msg.get(), params.toObject());
                header.set_params(msg->SerializeAsString());
            }
        }
    }
    QByteArray out(int(header.ByteSizeLong()), Qt::Uninitialized);
    if (!out.isEmpty() && !header.SerializeToArray(out.data(), out.size()))
        return {};
    return out;
}

QByteArray encodeResize(int cols, int rows) {
    godeep::hostipc::ResizePayload payload;
    payload.set_cols(cols);
    payload.set_rows(rows);
    QByteArray out(int(payload.ByteSizeLong()), Qt::Uninitialized);
    if (!out.isEmpty() && !payload.SerializeToArray(out.data(), out.size()))
        return {};
    return out;
}

DecodedResponse decodeResponse(const QString &method, const QByteArray &payload) {
    DecodedResponse out;
    godeep::hostipc::ResponseHeader header;
    if (!header.ParseFromArray(payload.constData(), payload.size())) {
        out.error = QStringLiteral("invalid response");
        return out;
    }
    out.ok = header.ok();
    out.error = qview(header.error());
    if (!out.ok)
        return out;
    const Method *m = lookup(method);
    if (m && m->result)
        out.result = messageJson(m->result, header.result(), true);
    return out;
}

QJsonValue decodeData(const QString &method, const QByteArray &payload) {
    const Method *m = lookup(method);
    if (!m || !m->data)
        return {};
    return messageJson(m->data, std::string(payload.constData(), size_t(payload.size())), true);
}

} // namespace hostipc
