# Kimi's Mod Loader

One Windows program that installs mods made with KIS. It is separate from KIS; the only shared code is `ui/reader.js`.

## Build

    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o "Kimis Mod Loader.exe" .

Go 1.22 or newer, no other dependencies. The icon and version come from `rsrc_windows_amd64.syso`, made from `winres/` with:

    x86_64-w64-mingw32-windres --preprocessor=cpp --preprocessor-arg=-P -i winres/app.rc -o rsrc_windows_amd64.syso -O coff

## Files

| file | does |
|---|---|
| `swf.go` | finds which shapes a mod changed, combines mods, writes the `.swf` |
| `swz.go` | stage archive: finds the key, reads, swaps single stages, writes |
| `mod.go` | the `.kmod` format, importing, the library |
| `engine.go` | keeping originals, applying (also over older mods), restoring, noticing game updates |
| `catalogue.go` | the online catalogue, and the Share button |
| `main.go` | the local server and window |
| `platform_windows.go` | finding Steam, the administrator prompt, opening the window |
| `colors.go` | one mod in several colors: spotting them, choosing one |
| `parts.go` | what each game file is called: SFX_1 is Dashes, and so on |
| `ui/showcase.js` | every animation in a mod, file by file, beside the original |
| `face.go` | keeping the pictures a mod is shown by |
| `ui/faces.js` | drawing those pictures from the mod's own art, and playing them |
| `ui/reader.js` | the reading half of KIS's `core.js`, copied |
| `ui/` | the interface |

## Publishing the catalogue

Share writes to `Documents\Kimis Mod Loader`: `catalogue.json`, `mods\`, `previews\`.
Put those three in a public repository. The address is `defaultCatalogue` in `catalogue.go`.

## Sound

`ui/apply.mp3` plays when Apply is pressed. Players can switch it off at the bottom right.

## Tests

`go test .` needs real Brawlhalla files and KIS output; paths are at the top of `swf_test.go`. Without them the tests skip.
On Linux, `KML_GAME`, `KML_DATA`, `KML_PORT` and `KML_STAY` run it against a copy of the game.
