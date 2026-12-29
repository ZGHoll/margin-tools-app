# Margin Tools for Windows

A small tray app for [Margin Tools](https://www.curseforge.com/wow/addons/margintools), the free gold-making addon for
WoW: Forever, and [margintools.app](https://margintools.app). It does the work outside the game:

- **Fresh prices.** Every 10 minutes it checks margintools.app for newer prices and puts them in the addon's folder,
  Europe's when you play there. The game reads it on the next `/reload`.
- **Uploads by itself.** When the game saves your scans, nodes and dungeon runs, it sends them to Margin, so you never
  have to paste a code. Exactly what is sent, and what never is: [PRIVACY.md](PRIVACY.md).
- **margintools.app knows you.** Turn on "Keep margintools.app up to date" and the site shows your professions, level and
  auction house in your browser, without pasting a code. Off until you turn it on.
- **Out of the way.** One icon by the clock and one small window.

Free, no ads, no account. Made by Suln. An unofficial fan-made tool, not affiliated with or endorsed by Blizzard
Entertainment.

## Install

You need 64-bit Windows 10 or 11, the Margin Tools addon, and Microsoft Edge WebView2 Runtime (part of Windows 11).

1. Install the addon and log in once.
2. Unzip the app somewhere you'll keep it and open `MarginTools.exe`.
3. It finds your game by itself. Click Start.

## Uninstall

1. In the app's window, turn off **Start with Windows** (it's off unless you turned it on). Then right-click the icon by
   the clock and quit.
2. Delete `MarginTools.exe`.
3. To remove its settings too, delete the folders `%APPDATA%\Margin Tools` and, if it's there, `%LOCALAPPDATA%\Margin Tools`.

The addon keeps working without the app.

## What it touches on your PC

It reads the addon's own saved file (`MarginScanner.lua`) and writes the addon's `Prices.lua` (`PricesEU.lua` if you play in
Europe: it reads the region from the game's `WTF\Config.wtf`, nothing else in there), plus its own settings in the folders above. It also writes the addon's `Accounts.lua`: each WoW account's profession
cooldowns (character, cooldown, when it's ready), so every account's Margin Tools can show the others' (`cooldowns.go`). With Start with Windows on, it also has a line in your user's startup list. Nothing else. When a
new version is out it asks, and downloads nothing until you click Update. The update comes from this project's own releases,
has to match the SHA-256 on margintools.app, and is taken back if the new version doesn't start (`selfupdate.go`).

## Bugs and ideas

**Report a bug**, in the app's window or its menu by the clock, opens [Margin's Discord](https://margintools.app/discord).
You can also open an issue here.

## Build

```
go vet ./...
go test ./...
go build -trimpath -ldflags "-H windowsgui" -o MarginTools.exe .
```

Every push is tested and built by GitHub Actions ([build.yml](.github/workflows/build.yml)). After changing `appVersion` in
`main.go` or the icon, run `go run ./winres/make` and commit the `.syso` files; a test fails until then. Tests use a fake
server and a temporary folder, and never open a window.

The site has a `trimFile` that decides what an upload holds, and `trim.go` is its twin. `testdata/*.want` is the site's own
output, and both projects test against it.

## Code signing policy

See [CODE_SIGNING.md](CODE_SIGNING.md).

## License

[GPL-3.0-or-later](LICENSE). The libraries and fonts inside have their own licenses, in [licenses](licenses).
