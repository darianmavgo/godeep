# TLS with Chromium's hello

This is Go's `crypto/tls` from **Go 1.27.5**, copied so that a connection can
start as BoringSSL starts it for Chromium 162. Only Gomium uses it (through
`pkg/web/wire`, with `tls.hello` BoringSSL in the mode's table); everything else
in godeep has Go's own `crypto/tls`. HTTP/3 has that too, through quic-go.

- `hello.go`, `standard.go` and `sessions.go` are godeep's. In the other files every change is
  marked `godeep`, except for import lines. Without `Config.Hello` they do what
  Go does.
- Cryptography is Go's: the copy calls `crypto/...` and `x/crypto`. `internal/`
  has stand-ins for what only Go's own tree may import. The key schedule there
  (`tls12`, `tls13`) is Go's too, on the public `crypto/hkdf` and `crypto/hmac`.
- Certificates and host names are checked by the same code as in Go. The 15
  intermediates that a server is told of (`tls.trust_anchors`) help to build a
  chain; they are never trusted without a root.
- `Hello.Check` refuses to offer what this package can't do.

## When Go changes

This copy doesn't get Go's fixes by itself. **With each release of Go**, also
the small ones: `diff -r` the `src/crypto/tls` (and `crypto/internal/fips140/tls12`,
`tls13`) of the version above and of the new one, make the same changes here, and
change the version above.

Then run Go's own tests: copy its `*_test.go` and `testdata` beside these files,
without the tests for FIPS, BoGo, links and examples, with the imports changed
as here and stand-ins for `testenv` and `cryptotest`. They aren't kept here, as
many of them replay recordings. With 1.27.5 all 573 passed (2026-12-24);
`TestCloneNonFuncFields` has to be told of `Hello`. BoringSSL's test server
(`ssl/test/runner`, a Go package) has application settings, compressed
certificates and trust anchors for trying `hello.go`; that passed the same day, also when a connection went on with a session.
