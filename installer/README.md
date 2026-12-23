# The installers

How the three installer files of a release are built and why they are built
this way. Installing them is in [`docs/install.md`](../docs/install.md).

## Choices worth keeping

- PATH is edited by `modelmux.exe path add|remove` itself
  (`internal/cli/path_windows.go`), not by NSIS: NSIS registry strings stop
  at 1024 characters and PowerShell expands `%VARS%`, each of which corrupts
  a PATH. The value is written as `REG_EXPAND_SZ`, `%USERPROFILE%` entries
  untouched, and running programs are told through `WM_SETTINGCHANGE`.
- The Windows installer is per user and never asks for elevation. A silent
  update can therefore replace it without a UAC prompt.
- The `.deb` installs no service unit and starts nothing at boot.
- The tarball holds an empty `.modelmux-portable` marker beside the program. It
  says the folder is the user's own, so a program found there may be replaced
  in place.

## Building them

```sh
pwsh -File installer/windows/build.ps1        # needs Go + NSIS (makensis)
bash installer/linux/build.sh                 # needs Go + dpkg-deb (WSL is fine)
bash installer/linux/install-test.sh          # Docker: ubuntu 22.04/24.04, debian 12/13
```

Outputs land in `dist/` (`dist/linux/` for the Linux pair). The version is
read from `internal/cli/cli.go`, the one place it lives, so an installer
cannot carry a different number from the binary it installs. On a `v*` tag,
`.github/workflows/build.yml` runs both builds on the matching runner and
attaches the three installer files to the release.

## Prepared for the updater (not built yet)

The installers and asset names follow what an in-app updater needs; the
check/download/apply code does not exist yet. The design notes come from
Aetox Harness (`internal/update/`, `cmd/aetox/installer/aetox-cli.nsi`), whose
updater has been used in production:

| piece | already in place | what the updater will add |
|:--|:--|:--|
| Windows channel | per-user NSIS install; `/S /D=<folder>` replaces the exe silently; `path add` is idempotent | detect the channel from the exe path (`%LOCALAPPDATA%\Programs\modelmux`), wait for the hub process to exit, run the setup silently, start `modelmux -config …` again |
| Linux portable channel | tarball with `.modelmux-portable` marker | detect the marker beside the exe, swap the binary (rename aside works on Linux), restart |
| Linux `.deb` channel | root-owned in `/usr/bin` | no self-update — point at the release page |
| release check | `v*` tags publish `SHA256SUMS.txt` | query the releases list (`/releases?per_page=30`, not `/latest` — Aetox's `update.go` explains the tool archive that broke every install), parse `v*` tags, fail open, cache the ETag, `MODELMUX_DISABLE_UPDATE_CHECK` to switch it off |
| verification | SHA-256 sums | a signature over the checksums (Aetox signs `checksums.txt` into `checksums.txt.sig` with ed25519 and embeds the public key) checked before hashing; the installers are unsigned today, which also earns a SmartScreen warning on Windows |
| Windows exe identity | NSIS installer carries version info and icon | the exe itself has no version resource or icon yet; Aetox's `cmd/enginewinres` exists because an unnamed exe tripped Defender's cloud classifier |

Open question for the updater, not decided here: the hub is a server, not a
window — "restart to update" means interrupting whatever requests are in
flight, so the design has to say whether the hub restarts itself, asks the
user, or only stages the new version until the next start.
