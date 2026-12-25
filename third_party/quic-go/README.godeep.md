# quic-go, vendored for godeep

[quic-go](https://github.com/quic-go/quic-go) (MIT) v0.61.0: QUIC and HTTP/3, for
Gomium (`pkg/web/fetch`) and GoOutside. Its tests, mocks, examples and metrics are
left out. `go.mod` at the repo root replaces the module with this directory.
Changed places say "godeep".

- `Config.TLSClient`: a client can bring another TLS than `crypto/tls`
  (`internal/handshake/tls_client.go`). Gomium brings `pkg/web/tls` through
  `pkg/web/wire/quic.go`, for the hello of Chromium.
- `http3.Transport.Arrange` gives the headers of a request an order. Upstream sends
  them in the random order of a Go map.
- `http3/trace.go`: upstream's name for a connection of which `httptrace` only gets the
  addresses is another one here; the name is all that changed.
- `http3/early.go` sends a request that is marked `Early` before the handshake has ended,
  and `NextClientConn` goes on after the server has refused that. `early_streams.go` mends a
  mistake of upstream there: giving up a refused stream reset the new one with its number.
- `MaxPacketBufferSize` is 1472 instead of 1452, and `MaxActiveConnectionIDs` 5
  instead of 4: both are told to the server, and are Chromium 162's.

Without `TLSClient`, `Arrange` and `Style` everything is as upstream. This copy has to follow the fixes
of quic-go (`docs/SecurityAuditLog.md`).

- `http3/table` is QPACK with its table (RFC 9204), as quiche encodes, and
  `http3/style.go` (`Transport.Style`) uses it: with it the client keeps a table, sends a
  setting and a frame without a meaning, and tells priorities in frames of their own.
  Without a `Style` the headers go through `github.com/quic-go/qpack` as upstream.

Of the transport parameters, Google's connection options (0x7128) are left out.
