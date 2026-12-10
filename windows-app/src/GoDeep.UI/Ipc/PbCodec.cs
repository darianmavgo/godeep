using System.Collections;
using System.Text.Json;
using System.Text.Json.Nodes;
using Google.Protobuf;
using Google.Protobuf.Reflection;

namespace GoDeep.UI.Ipc;

/// <summary>
/// Binary protobuf for pkg/hostipc. The window keeps its snake_case DTOs.
/// A call serializes the DTO to a JSON object, then this writes that object
/// with the generated messages in <see cref="Pb"/>. Replies come back as a
/// <see cref="JsonElement"/> of the result (list wrappers unwrapped, SQL
/// rows as arrays of cells) so the existing deserializers stay.
/// </summary>
static class PbCodec
{
    // name|params|result|data  (empty means none). data is the FrameData
    // message; tty, exec and dmesg stay raw bytes.
    const string MethodLines = """
    // METHOD-BEGIN
    daemon.ping||PingResult|
    daemon.shutdown||ShutdownResult|
    ui.activate|UIEvent|HandledResult|
    ui.listen||Subscribed|UIEvent
    catalog.get||CatalogResult|
    ui.target|UITargetParams|UITargetResult|
    exec.run|ExecParams|ExecResult|
    tty.open|TTYOpenParams|TTYOpenResult|
    tty.complete|CompleteParams|CompleteResult|
    proc.list||ProcList|
    proc.goroutines|GoroutineQuery|GoroutineList|
    proc.kill|KillParams|KilledResult|
    vfs.volumes||VolumeList|
    vfs.readdir|VFSPathParams|VFSDir|
    vfs.read|VFSPathParams|VFSReadResult|
    vfs.write|VFSWriteParams||
    vfs.mkdir|VFSPathParams||
    vfs.remove|VFSPathParams||
    sql.tables|SQLTablesParams|SQLTableList|
    sql.query|SQLQueryParams|SQLQueryResult|
    focus.status||FocusStatusResult|
    focus.hosts||FocusHostsResult|
    focus.action|FocusActionParams|FocusStatusResult|
    settings.namespaces||NamespaceList|
    settings.list|NamespaceQuery|SettingsList|
    settings.set|SettingsMutateParams||
    settings.delete|SettingsMutateParams||
    telemetry.subscribe|TelemetryQuery|Subscribed|TelemetrySnapshot
    dmesg.subscribe||Subscribed|
    goshare.status||GoShareStatusResult|
    goshare.subscribe||Subscribed|GoShareEventDTO
    goshare.scan||GoShareStatusResult|
    goshare.send|GoShareSendParams|GoShareTransferDTO|
    goshare.respond|GoShareRespondParams|OKResult|
    goshare.untrust|GoShareUntrustParams|OKResult|
    goshare.config|GoShareConfigParams|GoShareStatusResult|
    ui.view|UIViewParams|Subscribed|UIViewFrame
    ui.input|UIInputParams|UIInputResult|
    // METHOD-END
    """;

    sealed record Method(string? Params, string? Result, string? Data);

    static readonly Dictionary<string, Method> Methods = ParseMethods();

    static readonly Dictionary<string, string> Unwrap = new()
    {
        ["ProcList"] = "procs",
        ["GoroutineList"] = "goroutines",
        ["VolumeList"] = "volumes",
        ["VFSDir"] = "entries",
        ["SQLTableList"] = "tables",
        ["NamespaceList"] = "namespaces",
        ["SettingsList"] = "items",
    };

    public static byte[] EncodeRequest(string method, JsonElement? parameters)
    {
        var header = new Pb.RequestHeader { Method = method };
        if (parameters is { ValueKind: JsonValueKind.Object } obj
            && Methods.TryGetValue(method, out var spec)
            && spec.Params is string name
            && obj.EnumerateObject().Any()
            && Find(name) is MessageDescriptor desc)
        {
            var msg = New(desc);
            Fill(msg, obj);
            header.Params = msg.ToByteString();
        }
        return header.ToByteArray();
    }

    public static byte[] EncodeResize(int cols, int rows) =>
        new Pb.ResizePayload { Cols = cols, Rows = rows }.ToByteArray();

    public static ResponseHeader DecodeResponse(string method, byte[] payload)
    {
        Pb.ResponseHeader header;
        try
        {
            header = Pb.ResponseHeader.Parser.ParseFrom(payload);
        }
        catch (InvalidProtocolBufferException)
        {
            return new ResponseHeader { Ok = false, Error = "invalid response" };
        }
        var dto = new ResponseHeader { Ok = header.Ok, Error = header.Error };
        if (!dto.Ok)
        {
            return dto;
        }
        if (Methods.TryGetValue(method, out var spec) && spec.Result is string name)
        {
            dto.Result = MessageJson(name, header.Result.ToByteArray(), top: true);
        }
        return dto;
    }

    public static T? DecodeData<T>(string message, byte[] payload)
    {
        JsonElement? json = MessageJson(message, payload, top: true);
        if (json is null)
        {
            return default;
        }
        return json.Value.Deserialize<T>();
    }

    static JsonElement? MessageJson(string name, byte[] bytes, bool top)
    {
        MessageDescriptor? desc = Find(name);
        if (desc is null)
        {
            return null;
        }
        IMessage msg;
        try
        {
            msg = desc.Parser.ParseFrom(bytes);
        }
        catch (InvalidProtocolBufferException)
        {
            return null;
        }
        return JsonSerializer.SerializeToElement((JsonNode)ToNode(msg, top));
    }

    static void Fill(IMessage msg, JsonElement obj)
    {
        foreach (JsonProperty prop in obj.EnumerateObject())
        {
            if (prop.Value.ValueKind is JsonValueKind.Null or JsonValueKind.Undefined)
            {
                continue;
            }
            FieldDescriptor? field = msg.Descriptor.FindFieldByName(prop.Name);
            if (field is null)
            {
                continue;
            }
            if (field.IsMap && prop.Value.ValueKind == JsonValueKind.Object)
            {
                var dict = (IDictionary)field.Accessor.GetValue(msg);
                foreach (JsonProperty entry in prop.Value.EnumerateObject())
                {
                    dict[entry.Name] = entry.Value.ValueKind == JsonValueKind.String
                        ? entry.Value.GetString() ?? ""
                        : entry.Value.ToString();
                }
                continue;
            }
            if (field.IsRepeated && prop.Value.ValueKind == JsonValueKind.Array)
            {
                var list = (IList)field.Accessor.GetValue(msg);
                foreach (JsonElement el in prop.Value.EnumerateArray())
                {
                    if (field.FieldType == FieldType.Message)
                    {
                        list.Add(Nested(field.MessageType, el));
                    }
                    else if (Scalar(field, el) is object value)
                    {
                        list.Add(value);
                    }
                }
                continue;
            }
            if (field.FieldType == FieldType.Message && prop.Value.ValueKind == JsonValueKind.Object)
            {
                field.Accessor.SetValue(msg, Nested(field.MessageType, prop.Value));
                continue;
            }
            if (Scalar(field, prop.Value) is object scalar)
            {
                field.Accessor.SetValue(msg, scalar);
            }
        }
    }

    static IMessage Nested(MessageDescriptor desc, JsonElement el)
    {
        IMessage msg = New(desc);
        if (desc.Name == "StringRow" && el.ValueKind == JsonValueKind.Array)
        {
            FieldDescriptor? cells = desc.FindFieldByName("cells");
            var list = (IList)cells!.Accessor.GetValue(msg);
            foreach (JsonElement c in el.EnumerateArray())
            {
                list.Add(c.ValueKind == JsonValueKind.String ? c.GetString() ?? "" : c.ToString());
            }
            return msg;
        }
        if (el.ValueKind == JsonValueKind.Object)
        {
            Fill(msg, el);
        }
        return msg;
    }

    static object? Scalar(FieldDescriptor field, JsonElement v)
    {
        try
        {
            return field.FieldType switch
            {
                FieldType.Bool => v.ValueKind switch
                {
                    JsonValueKind.True => true,
                    JsonValueKind.False => false,
                    JsonValueKind.Number => v.GetDouble() != 0,
                    JsonValueKind.String => v.GetString() is "true" or "1",
                    _ => false,
                },
                FieldType.Int32 => v.ValueKind == JsonValueKind.String ? int.Parse(v.GetString()!) : v.GetInt32(),
                FieldType.Int64 => v.ValueKind == JsonValueKind.String ? long.Parse(v.GetString()!) : v.GetInt64(),
                FieldType.UInt64 => v.ValueKind == JsonValueKind.String ? ulong.Parse(v.GetString()!) : v.GetUInt64(),
                FieldType.Double => v.ValueKind == JsonValueKind.String ? double.Parse(v.GetString()!) : v.GetDouble(),
                FieldType.String => v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : v.ToString(),
                _ => null,
            };
        }
        catch (FormatException)
        {
            return null;
        }
        catch (OverflowException)
        {
            return null;
        }
    }

    static JsonNode ToNode(IMessage msg, bool top)
    {
        MessageDescriptor desc = msg.Descriptor;
        if (desc.Name == "StringRow")
        {
            return Repeated(msg, desc.FindFieldByName("cells")!);
        }
        if (top && Unwrap.TryGetValue(desc.Name, out string? fieldName))
        {
            return Repeated(msg, desc.FindFieldByName(fieldName)!);
        }
        var obj = new JsonObject();
        foreach (FieldDescriptor field in desc.Fields.InFieldNumberOrder())
        {
            if (field.IsMap)
            {
                var map = new JsonObject();
                foreach (DictionaryEntry entry in (IDictionary)field.Accessor.GetValue(msg))
                {
                    map[entry.Key?.ToString() ?? ""] = JsonValue.Create(entry.Value?.ToString() ?? "");
                }
                obj[field.Name] = map;
                continue;
            }
            if (field.IsRepeated)
            {
                obj[field.Name] = Repeated(msg, field);
                continue;
            }
            if (field.FieldType == FieldType.Message)
            {
                if (field.Accessor.HasValue(msg))
                {
                    obj[field.Name] = ToNode((IMessage)field.Accessor.GetValue(msg), false);
                }
                continue;
            }
            // proto3 optional stays absent until the server set it.
            if (field.HasPresence && !field.Accessor.HasValue(msg))
            {
                continue;
            }
            obj[field.Name] = JsonSerializer.SerializeToNode(field.Accessor.GetValue(msg));
        }
        return obj;
    }

    static JsonArray Repeated(IMessage msg, FieldDescriptor field)
    {
        var arr = new JsonArray();
        foreach (object? item in (IList)field.Accessor.GetValue(msg))
        {
            if (item is null)
            {
                continue;
            }
            if (field.FieldType == FieldType.Message)
            {
                arr.Add(ToNode((IMessage)item, false));
            }
            else
            {
                arr.Add(JsonSerializer.SerializeToNode(item));
            }
        }
        return arr;
    }

    static IMessage New(MessageDescriptor desc) => (IMessage)Activator.CreateInstance(desc.ClrType)!;

    static MessageDescriptor? Find(string name)
    {
        foreach (MessageDescriptor desc in Pb.HostipcReflection.Descriptor.MessageTypes)
        {
            if (desc.Name == name)
            {
                return desc;
            }
        }
        return null;
    }

    static Dictionary<string, Method> ParseMethods()
    {
        var table = new Dictionary<string, Method>();
        foreach (string raw in MethodLines.Split('\n'))
        {
            string line = raw.Trim();
            if (line.Length == 0 || line.StartsWith("//", StringComparison.Ordinal))
            {
                continue;
            }
            string[] p = line.Split('|');
            if (p.Length != 4)
            {
                continue;
            }
            static string? Opt(string s) => s.Length == 0 ? null : s;
            table[p[0]] = new Method(Opt(p[1]), Opt(p[2]), Opt(p[3]));
        }
        return table;
    }
}
