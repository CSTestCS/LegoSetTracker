# Lego Set Tracker

A Windows app that keeps an inventory of every LEGO set, part and minifigure you
own. Enter set numbers and it works out the rest.

## Using it

Run `LegoSetTracker.exe`; there is nothing to install. The first start downloads
the parts catalogue (about 18 MB). Windows may warn that the publisher is unknown
because the file is not code-signed: choose **More info**, then **Run anyway**.

- **Sets**: type a set number and press Enter, or paste several at once. If LEGO
  reused a number, you choose which set you have. You can also search by name.
- **Completeness**: a new set starts as Unknown; set it to Incomplete or Complete on
  its page. While it is Incomplete you can mark each piece as found, including
  minifigure pieces. Once everything is found it becomes Complete by itself. Reset
  marks everything as not found again. Each copy of a set is tracked separately.
- **A set's page**: its parts, minifigures (with their parts) and instructions.
  Each part lists your other sets that contain it, in the same color and in other
  colors.
- **Instructions**: LEGO's own PDF booklets and official alternate builds open
  inside the app and are kept for offline use. LEGO.com has nothing for many older
  sets, so the page links to the matching number list on
  [WorldBricks](https://www.worldbricks.com/en/), which opens in your browser. Fan-designed alternates link
  to Rebrickable, or are listed in the app once you add a free Rebrickable API key
  in Settings.
- **Parts**: everything you own, or every LEGO part. Filter by size, color,
  category, rarity, print, transparency and minifigure use; sort by any column.
  Search accepts names, part numbers, colors and sizes together: `red brick 2x4`,
  `plate 1x*`, `slope 1x2x2/3`. `4x2` and `2x4` mean the same.
- **Minifigures**: every figure you own and the sets it came from.

Rarity is the number of LEGO sets ever released that contain the part in that
color, including inside minifigures.

### Where your data is

Your collection is `%APPDATA%\LegoSetTracker\collection.json`, with the previous
version beside it as `collection.json.bak`. Copy that file to back it up. The
catalogue and saved instructions are in `%LOCALAPPDATA%\LegoSetTracker` and can be
downloaded again. Images load from the internet.

## Limits

- Part totals are what each set contained when new, even while a set is Incomplete.
- Sizes come from part names, because the catalogue has no size field. Parts
  without a size in their name (most minifigure parts, for example) are not found
  by size searches.

## Building

With [Go](https://go.dev/dl/) installed, run `./build.sh`. To work on the interface
in a browser on any system:

```
go run . -serve 127.0.0.1:8321 -data ./dist/dev
```

| File | Purpose |
| --- | --- |
| `catalog.go` | Loads the Rebrickable export; set contents and rarity |
| `dims.go` | Reads sizes from part names and search text |
| `partsquery.go` | Part filters, search and sorting |
| `collection.go` | Your sets, saved safely |
| `progress.go` | Set status and found pieces |
| `instructions.go` | LEGO.com booklets and Rebrickable alternates |
| `app.go`, `server.go` | Startup, catalogue updates, local API |
| `window_windows.go` | The app window (WebView2) |
| `web/` | The interface |

Set, part and minifigure data and images are from
[Rebrickable](https://rebrickable.com/). LEGO® is a trademark of the LEGO Group,
which does not sponsor, authorize or endorse this app.
