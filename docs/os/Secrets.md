# Secrets: API keys and tokens

godeep keeps every API key and token in godeep.db, namespace `secrets`, under
the name of the environment variable a program would read it from:

| Name | Used by | Make one at |
|---|---|---|
| `ANTHROPIC_API_KEY` | `claude` | https://console.anthropic.com/settings/keys |
| `XAI_API_KEY` | `grok` | https://console.x.ai (API keys) |
| `GEMINI_API_KEY` | `agy` / `antigravity` (Gemini) | https://aistudio.google.com/apikey |

The list is `settings.KnownSecrets` (`pkg/settings/secrets.go`); any other
name (such as `GOOGLE_OAUTH_CLIENT_SECRET`) can be stored too.

## Finding and loading them

- In the shell: `secrets` lists which are set, where each came from and when
  (never a value), and where to make the missing ones. `secrets set NAME`
  asks for the value without echoing it (`secrets set NAME VALUE` for
  scripts); `secrets get NAME` prints one; `secrets rm NAME`;
  `secrets import VOLUME:PATH` reads a `.env` file of `NAME=VALUE` lines, and
  on a hosted godeep `secrets import` takes the known ones from the host's
  environment.
- In SQL: the `secrets` view (`name, source, updated, target`) has no value
  column.
- In Go: `st.Secret(ctx, "XAI_API_KEY")`. In the shell package every
  environment lookup (`lookupShellEnv`) finds secrets by name, after the
  shell's own variables and `setenv`, before the host process's environment.

## How they get to every godeep: like the dev SSH keys

`make secrets` (`cmd/godev/secrets.go`) does for API keys what `make keys`
does for the SSH keys (`dev.ssh`):

1. This host's godeep.db is where they live. `PRIVATE_DIR/secrets.env`
   (default `../godeep-private/secrets.env`, when present) and the known
   names set in this host's environment go into it.
2. GODEEPDATA's godeep.db, when it is mounted here (`GODEEPDATA_MNT`, or
   `/mnt/godeepdata` on Omarchy when that variable is left at its default),
   is merged both ways, so a key set in godeep on the Mac comes back.
3. `apps/sh/secrets/secrets.json` (gitignored, mode 0600) gets them all and
   is embedded in every image (`make kernel` runs `make secrets`, as it runs
   `make keys`). When `PRIVATE_DIR/ai/` or either godeep.db has CLI OAuth/OIDC
   credentials (`claude.credentials.json`, `grok.auth.json`,
   `antigravity.oauth_creds.json`), `make secrets` (`syncAIAuth`) merges host
   godeep.db ↔ GODEEPDATA godeep.db ↔ `PRIVATE_DIR/ai/` (**freshest expiry
   wins**) and writes `apps/sh/secrets/ai_auth.json` (gitignored, mode 0600).
   godeep merges both into its own godeep.db on first use after boot (newer
   expiry wins, so a fresher token refreshed natively is never overwritten by
   an older image). That covers Parallels and a fresh Mac.

Every merge is newer-wins (`MergeSecrets`, `mergeImageAIAuth`): a copy never
replaces a secret changed since, so `secrets set` or an on-device OAuth
refresh sticks.

The passwords of web sites aren't secrets in this sense: they are encrypted in
`web_secrets`, with a key in `web_vault_keys` that Windows protects (DPAPI) and
that no machine gives to another (`pkg/settings/weblogins.go`). Their
notes are encrypted the same way. A file that chrome://password-manager exports
is plain text, as Chromium's is.

The values are plain text in godeep.db and in the image, as the SSH host key
already is: anyone who can read GODEEPDATA or the boot image can read them.

## How OAuth auto-refresh works (Claude and Antigravity/Google)

### Claude (`apps/sh/claude.go`)

When no `ANTHROPIC_API_KEY` is set, `claude` uses the OAuth object stored in
`godeep.db` (`claude/oauth`, imported from Claude Code's
`~/.claude/.credentials.json` or synced via `make secrets`):

1. **Freshest copy wins (`claudeLoad`):** reads every mounted `godeep.db`
   (host + `GODEEPDATA`) and `~/.claude/.credentials.json` on a host, keeping
   the highest `expiresAt`.
2. **Automatic refresh (`claudeRefresh`):** when the access token is expired
   or within 5 minutes of expiry, godeep POSTs `grant_type=refresh_token` with
   Claude Code's OAuth `client_id` to
   `https://platform.claude.com/v1/oauth/token` directly over native Wi-Fi.
3. **Write-back (`claudeSave`):** because Anthropic rotates refresh tokens on
   every renewal, godeep writes the rotated `accessToken`, `refreshToken`, and
   `expiresAt` back to every `godeep.db` (and `~/.claude/.credentials.json` on
   a host). On the next build, `make secrets` pulls the newer token back from
   `GODEEPDATA` into the host database and embedded image.
4. **Known limits:**
   - **Refresh-token race:** if Claude Code on another OS/session renews the
     same login before godeep syncs it, the shared single-use refresh token is
     invalidated and godeep's copy fails to renew until re-imported
     (`claude auth import` or `make secrets`).
   - **Model restriction:** Anthropic's bare OAuth endpoint rejects newer
     Sonnet/Opus models with HTTP 429; godeep defaults OAuth sessions to
     `claude-haiku-4-5-20251001` and auto-falls back on 429.
   - Anthropic's terms reserve Pro/Max OAuth logins for its own apps; storing
     `ANTHROPIC_API_KEY` in `secrets` avoids all three limits.

### Antigravity / `agy` (`apps/sh/antigravity.go`)

`agy` (and its aliases `antigravity` / `gemini`) supports three documented paths:

1. **API key via `make agy-setup` (recommended, standalone bare-metal Wi-Fi):**
   `make agy-setup` (`cmd/godev/agy_setup.go`) checks existing keys and gcloud
   ADC, can mint a restricted key automatically via `gcloud services api-keys
   create` (`--gcloud`), or opens a 1-paste localhost wizard alongside Google
   AI Studio—verifying the key live and syncing it to `../godeep-private/secrets.env`,
   host `godeep.db`, `GODEEPDATA:/godeep/godeep.db`, and `apps/sh/secrets/secrets.json`.
   You can also store one directly with `secrets set GEMINI_API_KEY` or `agy auth key`.
   On a running native Mac, `agy auth fetch [PEER]` (or `secrets fetch [PEER]`)
   pulls fresh keys and OAuth tokens live from a trusted `godeep-hosted` peer
   over GoOutside `StreamSecrets` (requires mTLS `GOOUTSIDE_KEY` or same-user
   Tailscale) without rebooting or rebuilding the image.
2. **GoOutside → host `agy` bridge (zero API key required):**
   Run `agy --peer HOST[:5640] "prompt"` (or save a default with `agy auth peer
   HOST[:5640]` / `AGY_PEER=HOST`). When `--peer` is passed—or when no local
   `GEMINI_API_KEY`/OAuth is configured—native `godeep` streams the turn over
   GoOutside `StreamAgent` (`pkg/gooutside/agent.go`) to a hosted `godeep` peer
   (`kernel/gooutside_agent_host.go`), which runs your already-authenticated
   host `agy -p` CLI over LAN, USB-C, or Tailscale.
3. **Google OAuth 2.0 (`antigravity/oauth`):** works the same way as
   `claude.go` (freshest-expiry load across stores, automatic refresh via
   `https://oauth2.googleapis.com/token`, and write-back to every `godeep.db`
   plus `~/.gemini/oauth_creds.json`), with two Google-specific requirements:
   - **Refresh requires `client_id` (and `client_secret` for Desktop
     clients):** `~/.gemini/oauth_creds.json` from `gemini-cli` omits
     `client_id`, so it cannot refresh on its own. Either run
     `agy auth client CLIENT_ID [CLIENT_SECRET]` once, import Google
     Application Default Credentials
     (`~/.config/gcloud/application_default_credentials.json`, which already
     includes `client_id`, `client_secret`, `refresh_token`, and
     `quota_project_id`), or sign in directly with `agy auth login` (PKCE
     OAuth 2.0 loopback flow on a host, which writes straight to both host
     `godeep.db` and mounted `GODEEPDATA`).
   - **Quota project (`x-goog-user-project`):** OAuth tokens with
     `cloud-platform` scope often need a GCP project ID with the Generative
     Language API enabled (`agy auth project PROJECT_ID` or
     `GOOGLE_CLOUD_PROJECT`; imported automatically from ADC's
     `quota_project_id`).
   - Note that the host `agy` CLI (`~/.gemini/antigravity-cli/`) authenticates
     through Antigravity's own internal service and does not write a portable
     OAuth or API-key file for `generativelanguage.googleapis.com`.
