# apps/sh/secrets

`make secrets` (cmd/godev secrets.go) writes `secrets.json` here: the
secrets namespace of this host's godeep.db, so the image carries them the way
`apps/sshd/keys/` carries the dev SSH keys. godeep folds them into its own
godeep.db on first use (a secret it changed since stays). Only this README is
tracked; `secrets.json` is gitignored and never committed.
