# Secrets: API keys and tokens

godeep keeps every API key and token in godeep.db, namespace `secrets`, under
the name of the environment variable a program would read it from:

| Name | Used by | Make one at |
|---|---|---|
| `ANTHROPIC_API_KEY` | `claude` | https://console.anthropic.com/settings/keys |
| `XAI_API_KEY` | `grok` | https://console.x.ai (API keys) |
| `GEMINI_API_KEY` | `antigravity` (Gemini) | https://aistudio.google.com/apikey |

The list is `settings.KnownSecrets` (`pkg/settings/secrets.go`); any other
name can be stored too.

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

`make secrets` (cmd/godev `secrets.go`) does for API keys what `make keys`
does for the SSH keys (`dev.ssh`):

1. This host's godeep.db is where they live. `PRIVATE_DIR/secrets.env`
   (default `../godeep-private/secrets.env`, when present) and the known
   names set in this host's environment go into it.
2. GODEEPDATA's godeep.db, when it is mounted here (`GODEEPDATA_MNT`, or
   `/mnt/godeepdata` on Omarchy when that variable is left at its default),
   is merged both ways, so a key set in godeep on the Mac comes back.
3. `apps/sh/secrets/secrets.json` (gitignored, mode 0600) gets them all and
   is embedded in every image (`make kernel` runs `make secrets`, as it runs
   `make keys`). When `PRIVATE_DIR/ai/` has CLI OAuth/OIDC files
   (`claude.credentials.json`, `grok.auth.json`,
   `antigravity.oauth_creds.json`), `make secrets` also syncs the freshest
   copy into godeep.db and `apps/sh/secrets/ai_auth.json` (gitignored, mode
   0600). godeep merges both into its own godeep.db on first use after boot.
   That covers Parallels and a fresh Mac.

Every merge is newer-wins (`MergeSecrets`): a copy never replaces a secret
changed since, so `secrets set` in godeep sticks.

The values are plain text in godeep.db and in the image, as the SSH host key
already is: anyone who can read GODEEPDATA or the boot image can read them.

## Why not the logins the CLIs keep

Claude Code, the Grok CLI and the Gemini CLI each keep an OAuth login
(`~/.claude/.credentials.json`, `~/.grok/auth.json`,
`~/.gemini/oauth_creds.json`) and renew it on their own. A copy of one in
godeep stops working the first time the CLI renews it (for Claude, the
renewal cancels the old refresh token), which is what broke `claude` in
godeep on 2026-12-09: its copy had expired on 12-06 and could not be renewed.
Anthropic's terms also reserve subscription (Pro/Max) OAuth logins for its
own apps. So each AI command tries its API key from `secrets` first; the
older `claude auth import` / `antigravity auth import` paths still work but
are not what `make secrets` carries.
