# Installing modelmux

Every file below is on the
[latest release](https://github.com/Mikedev115/modelmux/releases/latest). Pick
the one for your machine:

| file | for |
|:--|:--|
| `modelmux-setup.exe` | Windows 10/11, amd64: an installer for the current user |
| `modelmux-windows-amd64.exe` | Windows, amd64: the program alone, nothing installed |
| `modelmux_<version>_amd64.deb` | Debian and Ubuntu, amd64 |
| `modelmux-linux-amd64-portable.tar.gz` | any Linux, amd64: one folder you own |
| `modelmux-linux-amd64`, `modelmux-linux-arm64` | any Linux: the program alone |
| `modelmux-darwin-arm64` | macOS on Apple silicon |
| `modelmux-darwin-amd64` | macOS on Intel |
| `SHA256SUMS.txt` | the checksum of every file above |

modelmux does not bring a model or a model server with it. Install
[Ollama](https://ollama.com) or have a `llama-server` and a GGUF file ready.

## Windows

Run `modelmux-setup.exe`. It installs to `%LOCALAPPDATA%\Programs\modelmux`
without administrator rights, adds that folder to your **user** PATH and adds
an entry in Settings → Apps.

The installer is not signed yet, so SmartScreen says "Windows protected your
PC". Compare the checksum first (see *Check a download* below), then choose
**More info** → **Run anyway**.

Open a **new** terminal afterwards; one that was already open does not have the
new PATH.

- Silent install: `modelmux-setup.exe /S`. Add `/D=<folder>` last and without
  quotes to choose another folder.
- Remove: Settings → Apps → modelmux, or
  `"%LOCALAPPDATA%\Programs\modelmux\uninstall.exe" /S`.
- A hub that runs from the folder must be stopped first; the installer says so
  and waits.

## Debian and Ubuntu

```sh
sudo apt install ./modelmux_0.5.0_amd64.deb
modelmux version
```

The package puts one program in `/usr/bin` and needs nothing else. Remove it
with `sudo apt remove modelmux`.

## Any other Linux

```sh
curl -LO https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-linux-amd64-portable.tar.gz
tar -xzf modelmux-linux-amd64-portable.tar.gz
./modelmux/modelmux version
```

The folder is yours: put it anywhere, delete it to remove modelmux. On arm64
download `modelmux-linux-arm64` instead and make it executable with `chmod +x`.
The programs are static, so the distribution does not matter.

## macOS

```sh
curl -Lo modelmux https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-darwin-arm64
chmod +x modelmux
./modelmux version
```

Use `modelmux-darwin-amd64` on an Intel Mac. A copy downloaded with a browser
is quarantined because it is not signed; `xattr -d com.apple.quarantine modelmux`
clears that after you have compared the checksum.

## First start

```sh
modelmux init
modelmux -config hub.json
```

`init` writes `hub.json` in the current folder with Ollama on this machine as
the only backend. The second command serves it until Ctrl-C. Open
`http://127.0.0.1:11435/` for the web UI, and point any OpenAI client at
`http://127.0.0.1:11435/v1`. `modelmux doctor` says what is missing when
nothing is listed.

Nothing starts at boot: no Windows service and no systemd unit is installed.

## Check a download

Compare the file with its line in `SHA256SUMS.txt`.

On Windows:

```powershell
Get-FileHash modelmux-setup.exe -Algorithm SHA256
```

On Linux, in the folder with the download and `SHA256SUMS.txt`:

```sh
sha256sum --check --ignore-missing SHA256SUMS.txt
```

On macOS:

```sh
shasum -a 256 modelmux
```

## Update

modelmux does not update itself. Stop the hub, install the new file the same
way over the old one, and start the hub again. `hub.json`, its
`.metrics.jsonl` file and the `rag` folder live where you keep them; installing
and removing modelmux never touches them.

## Build it yourself

```sh
go build -o modelmux ./cmd/modelmux
```

Go is the only requirement. The installers are built by the scripts in
`installer/`, described in [`installer/README.md`](../installer/README.md).
