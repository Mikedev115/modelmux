# Installing modelmux

Three installer files come out of a release, built from the same commit as
the raw binaries:

| file | platform | what it does |
|:--|:--|:--|
| `modelmux-setup.exe` | Windows amd64 | NSIS installer, per user, no elevation |
| `modelmux_<version>_amd64.deb` | Debian/Ubuntu amd64 | puts `modelmux` in `/usr/bin` |
| `modelmux-linux-amd64-portable.tar.gz` | any Linux amd64 | one `modelmux/` folder the user owns |

All release files are listed in `SHA256SUMS.txt`.

## Windows — `modelmux-setup.exe`

Installs to `%LOCALAPPDATA%\Programs\modelmux` as the current user (no UAC),
copies `modelmux.exe`, adds that folder to the **user** PATH, and registers
an entry in Settings → Apps (`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\modelmux`).

- Silent install: `modelmux-setup.exe /S` (`/D=<folder>` last, unquoted, picks
  another folder — the switches the future updater will use).
- Uninstall: Settings → Apps → modelmux, or
  `"%LOCALAPPDATA%\Programs\modelmux\uninstall.exe" /S`.
- PATH is edited by `modelmux.exe path add|remove` itself
  (`internal/cli/path_windows.go`), not by NSIS: NSIS registry strings stop
  at 1024 characters and PowerShell expands `%VARS%`, each of which corrupts
  a PATH. The value is written as `REG_EXPAND_SZ`, `%USERPROFILE%` entries
  untouched, and running programs are told through `WM_SETTINGCHANGE`.
- A hub running from the folder blocks the copy until it is stopped (the
  installer asks before copying).
- `hub.json` and anything else the user keeps are never removed.

## Linux — `.deb` and portable tarball

`modelmux_<version>_amd64.deb` installs `/usr/bin/modelmux` and
`/usr/share/doc/modelmux/copyright`. No service unit is installed and nothing
starts at boot: run `modelmux init` then `modelmux -config hub.json`
wherever you want the hub, or add your own service.

```sh
sudo apt install ./modelmux_0.4.0_amd64.deb
modelmux -version
sudo apt remove modelmux
```

`modelmux-linux-amd64-portable.tar.gz` unpacks to one `modelmux/` folder
holding the binary and an empty `.modelmux-portable` marker. The folder is
the user's own, so the future updater may replace the binary in place; the
`.deb` is root-owned and will only point at the release page.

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
