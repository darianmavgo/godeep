# HTTP/3's client, from quic-go

A copy of the client in `github.com/quic-go/quic-go/http3` v0.61.0 (license in
`LICENSE`), without the server and the tests. The one change: `Transport.Arrange`
gives the headers of a request the order of the browser's mode; the original sends
them in the random order of a Go map. Changed places say "godeep".

QUIC itself is quic-go's own package. When its version in `go.mod` changes, this
copy must follow it: compare the two directories.

What Chromium 162 says in its SETTINGS and this doesn't: a table for QPACK (65536
bytes, 100 blocked streams), which the decoder of `github.com/quic-go/qpack` can't
do, H3_DATAGRAM, and a random setting.
