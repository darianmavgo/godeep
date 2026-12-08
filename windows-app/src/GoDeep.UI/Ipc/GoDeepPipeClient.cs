using System.Buffers.Binary;
using System.Collections.Concurrent;
using System.IO;
using System.IO.Pipes;
using System.Net.Sockets;
using System.Security.Principal;
using System.Text.Json;
using System.Threading.Channels;

namespace GoDeep.UI.Ipc;

public sealed class IpcStreamHandle : IAsyncDisposable
{
    private readonly GoDeepPipeClient _client;
    private readonly Channel<byte[]> _dataChannel;
    private readonly TaskCompletionSource<ResponseHeader> _responseTcs;
    private int _disposed;

    internal IpcStreamHandle(
        uint streamId,
        GoDeepPipeClient client,
        Channel<byte[]> dataChannel,
        TaskCompletionSource<ResponseHeader> responseTcs)
    {
        StreamId = streamId;
        _client = client;
        _dataChannel = dataChannel;
        _responseTcs = responseTcs;
    }

    public uint StreamId { get; }

    public Task<ResponseHeader> ResponseTask => _responseTcs.Task;

    public IAsyncEnumerable<byte[]> ReadDataAsync(CancellationToken ct = default) =>
        _dataChannel.Reader.ReadAllAsync(ct);

    public Task SendDataAsync(ReadOnlyMemory<byte> data, CancellationToken ct = default) =>
        _client.WriteFrameAsync(StreamId, FrameKind.Data, data, ct);

    public Task SendResizeAsync(int cols, int rows, CancellationToken ct = default)
    {
        byte[] payload = JsonSerializer.SerializeToUtf8Bytes(new ResizePayload { Cols = cols, Rows = rows });
        return _client.WriteFrameAsync(StreamId, FrameKind.Resize, payload, ct);
    }

    public Task SendCloseAsync(CancellationToken ct = default) =>
        _client.WriteFrameAsync(StreamId, FrameKind.Close, ReadOnlyMemory<byte>.Empty, ct);

    public async Task CancelAsync()
    {
        if (Interlocked.Exchange(ref _disposed, 1) == 0)
        {
            _client.UnregisterStream(StreamId);
            _dataChannel.Writer.TryComplete();
            try
            {
                await _client.WriteFrameAsync(StreamId, FrameKind.Cancel, ReadOnlyMemory<byte>.Empty, CancellationToken.None);
            }
            catch
            {
                // Ignore pipe write errors during teardown.
            }
        }
    }

    public async ValueTask DisposeAsync() => await CancelAsync();
}

public sealed class GoDeepPipeClient : IAsyncDisposable
{
    private const int MaxFrameSize = 16 * 1024 * 1024;
    private const int HeaderSize = 9;

    // The named pipe to the local godeep.exe, or a TCP stream to a godeep on
    // another machine through its sshd (GODEEP_CONTROL, see RemoteEndpoint).
    private readonly Stream _pipe;
    private readonly Func<bool> _streamConnected;
    private readonly SemaphoreSlim _writeLock = new(1, 1);
    private readonly ConcurrentDictionary<uint, StreamSlot> _streams = new();
    private readonly CancellationTokenSource _cts = new();
    private readonly Task _readLoopTask;
    private uint _nextStreamId = 1;

    private sealed record StreamSlot(
        Channel<byte[]> Data,
        TaskCompletionSource<ResponseHeader> FirstResponse,
        TaskCompletionSource<ResponseHeader> FinalResponse);

    private GoDeepPipeClient(Stream stream, Func<bool> connected)
    {
        _pipe = stream;
        _streamConnected = connected;
        _readLoopTask = Task.Run(ReadLoopAsync);
    }

    public event Action? Disconnected;

    public bool IsConnected => _streamConnected() && !_cts.IsCancellationRequested;

    /// <summary>
    /// GODEEP_CONTROL=tcp://127.0.0.1:5643: a godeep on another machine (the
    /// Mac running godeep native, or Parallels), through its sshd:
    /// <c>ssh -N -L 127.0.0.1:5643:localhost:5643 root@HOST</c>
    /// (pkg/hostipc SSHForwardPort). Then no local godeep.exe is started and
    /// Quit never sends daemon.shutdown. null: the local named pipe.
    /// </summary>
    public static Uri? RemoteEndpoint()
    {
        string? v = Environment.GetEnvironmentVariable("GODEEP_CONTROL");
        if (string.IsNullOrWhiteSpace(v)) return null;
        if (Uri.TryCreate(v, UriKind.Absolute, out var u) && u.Scheme == "tcp" && u.Port > 0) return u;
        throw new InvalidOperationException($"GODEEP_CONTROL={v}: want tcp://HOST:PORT, e.g. tcp://127.0.0.1:5643");
    }

    public static bool IsRemote => RemoteEndpoint() is not null;

    public static string GetPipeName()
    {
        string sid = WindowsIdentity.GetCurrent().User?.Value
            ?? throw new InvalidOperationException("Unable to determine current Windows user SID.");
        return $"godeep-{sid}";
    }

    public static async Task<GoDeepPipeClient> ConnectAsync(int timeoutMs = 500, CancellationToken ct = default)
    {
        if (RemoteEndpoint() is Uri remote)
        {
            var sock = new Socket(SocketType.Stream, ProtocolType.Tcp) { NoDelay = true };
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
            timeout.CancelAfter(Math.Max(timeoutMs, 2000));
            try
            {
                await sock.ConnectAsync(remote.Host, remote.Port, timeout.Token).ConfigureAwait(false);
                var ns = new NetworkStream(sock, ownsSocket: true);
                return new GoDeepPipeClient(ns, () => sock.Connected);
            }
            catch
            {
                sock.Dispose();
                throw;
            }
        }

        var pipe = new NamedPipeClientStream(
            serverName: ".",
            pipeName: GetPipeName(),
            direction: PipeDirection.InOut,
            options: PipeOptions.Asynchronous);

        try
        {
            await pipe.ConnectAsync(timeoutMs, ct).ConfigureAwait(false);
            return new GoDeepPipeClient(pipe, () => pipe.IsConnected);
        }
        catch
        {
            await pipe.DisposeAsync().ConfigureAwait(false);
            throw;
        }
    }

    private uint AllocateStreamId() => Interlocked.Add(ref _nextStreamId, 2) - 2;

    internal void UnregisterStream(uint id) => _streams.TryRemove(id, out _);

    public async Task CallVoidAsync(string method, object? @params = null, CancellationToken ct = default)
    {
        _ = await CallRawAsync(method, @params, ct).ConfigureAwait(false);
    }

    public async Task<TResult> CallAsync<TResult>(string method, object? @params = null, CancellationToken ct = default)
    {
        JsonElement? raw = await CallRawAsync(method, @params, ct).ConfigureAwait(false);
        if (raw is null || raw.Value.ValueKind == JsonValueKind.Undefined || raw.Value.ValueKind == JsonValueKind.Null)
        {
            return default!;
        }
        return raw.Value.Deserialize<TResult>()!;
    }

    private async Task<JsonElement?> CallRawAsync(string method, object? @params, CancellationToken ct)
    {
        uint id = AllocateStreamId();
        var slot = CreateSlot();
        _streams[id] = slot;

        await using var reg = ct.Register(() =>
        {
            if (_streams.TryRemove(id, out var removed))
            {
                removed.Data.Writer.TryComplete();
                removed.FirstResponse.TrySetCanceled(ct);
            }
            _ = WriteFrameAsync(id, FrameKind.Cancel, ReadOnlyMemory<byte>.Empty, CancellationToken.None);
        });

        try
        {
            byte[] payload = SerializeRequest(method, @params);
            await WriteFrameAsync(id, FrameKind.Request, payload, ct).ConfigureAwait(false);
            ResponseHeader rh = await slot.FirstResponse.Task.WaitAsync(ct).ConfigureAwait(false);
            if (!rh.Ok)
            {
                throw new InvalidOperationException(string.IsNullOrWhiteSpace(rh.Error) ? $"RPC {method} failed" : rh.Error);
            }
            return rh.Result;
        }
        finally
        {
            _streams.TryRemove(id, out _);
            slot.Data.Writer.TryComplete();
        }
    }

    public async Task<IpcStreamHandle> OpenStreamAsync(string method, object? @params = null, CancellationToken ct = default)
    {
        uint id = AllocateStreamId();
        var slot = CreateSlot();
        _streams[id] = slot;

        byte[] payload = SerializeRequest(method, @params);
        await WriteFrameAsync(id, FrameKind.Request, payload, ct).ConfigureAwait(false);
        return new IpcStreamHandle(id, this, slot.Data, slot.FirstResponse);
    }

    private static StreamSlot CreateSlot()
    {
        var ch = Channel.CreateBounded<byte[]>(new BoundedChannelOptions(256)
        {
            SingleReader = false,
            SingleWriter = true,
            FullMode = BoundedChannelFullMode.Wait,
        });
        return new StreamSlot(
            ch,
            new TaskCompletionSource<ResponseHeader>(TaskCreationOptions.RunContinuationsAsynchronously),
            new TaskCompletionSource<ResponseHeader>(TaskCreationOptions.RunContinuationsAsynchronously));
    }

    private static byte[] SerializeRequest(string method, object? @params)
    {
        JsonElement? elem = null;
        if (@params is not null)
        {
            elem = JsonSerializer.SerializeToElement(@params);
        }
        return JsonSerializer.SerializeToUtf8Bytes(new RequestHeader
        {
            Method = method,
            Params = elem,
        });
    }

    internal async Task WriteFrameAsync(uint streamId, FrameKind kind, ReadOnlyMemory<byte> payload, CancellationToken ct)
    {
        if (payload.Length > MaxFrameSize)
        {
            throw new ArgumentOutOfRangeException(nameof(payload), $"Frame exceeds {MaxFrameSize} bytes.");
        }

        byte[] buf = new byte[HeaderSize + payload.Length];
        BinaryPrimitives.WriteUInt32BigEndian(buf.AsSpan(0, 4), (uint)payload.Length);
        BinaryPrimitives.WriteUInt32BigEndian(buf.AsSpan(4, 4), streamId);
        buf[8] = (byte)kind;
        if (!payload.IsEmpty)
        {
            payload.CopyTo(buf.AsMemory(HeaderSize));
        }

        await _writeLock.WaitAsync(ct).ConfigureAwait(false);
        try
        {
            await _pipe.WriteAsync(buf, ct).ConfigureAwait(false);
            await _pipe.FlushAsync(ct).ConfigureAwait(false);
        }
        finally
        {
            _writeLock.Release();
        }
    }

    private async Task ReadLoopAsync()
    {
        byte[] hdr = new byte[HeaderSize];
        try
        {
            while (!_cts.IsCancellationRequested && _streamConnected())
            {
                await ReadExactAsync(_pipe, hdr, _cts.Token).ConfigureAwait(false);
                uint length = BinaryPrimitives.ReadUInt32BigEndian(hdr.AsSpan(0, 4));
                uint streamId = BinaryPrimitives.ReadUInt32BigEndian(hdr.AsSpan(4, 4));
                FrameKind kind = (FrameKind)hdr[8];

                if (length > MaxFrameSize)
                {
                    break;
                }

                byte[] payload = length > 0 ? new byte[length] : [];
                if (length > 0)
                {
                    await ReadExactAsync(_pipe, payload, _cts.Token).ConfigureAwait(false);
                }

                if (!_streams.TryGetValue(streamId, out StreamSlot? slot))
                {
                    continue;
                }

                switch (kind)
                {
                    case FrameKind.Response:
                        var rh = JsonSerializer.Deserialize<ResponseHeader>(payload)
                                 ?? new ResponseHeader { Ok = false, Error = "Empty response" };
                        if (!slot.FirstResponse.TrySetResult(rh))
                        {
                            slot.FinalResponse.TrySetResult(rh);
                        }
                        break;

                    case FrameKind.Data:
                        await slot.Data.Writer.WriteAsync(payload, _cts.Token).ConfigureAwait(false);
                        break;

                    case FrameKind.Close:
                        slot.Data.Writer.TryComplete();
                        break;
                }
            }
        }
        catch
        {
            // Pipe closed or canceled.
        }
        finally
        {
            var err = new IOException("GoDeep daemon pipe disconnected.");
            foreach (var kv in _streams)
            {
                kv.Value.Data.Writer.TryComplete();
                kv.Value.FirstResponse.TrySetException(err);
                kv.Value.FinalResponse.TrySetException(err);
            }
            _streams.Clear();
            Disconnected?.Invoke();
        }
    }

    private static async Task ReadExactAsync(Stream s, Memory<byte> buffer, CancellationToken ct)
    {
        int offset = 0;
        while (offset < buffer.Length)
        {
            int n = await s.ReadAsync(buffer[offset..], ct).ConfigureAwait(false);
            if (n == 0)
            {
                throw new EndOfStreamException();
            }
            offset += n;
        }
    }

    public async ValueTask DisposeAsync()
    {
        await _cts.CancelAsync().ConfigureAwait(false);
        try
        {
            await _pipe.DisposeAsync().ConfigureAwait(false);
        }
        catch
        {
            // Ignore close errors.
        }
        try
        {
            await _readLoopTask.ConfigureAwait(false);
        }
        catch
        {
            // Ignore reader exit.
        }
        _writeLock.Dispose();
        _cts.Dispose();
    }
}
