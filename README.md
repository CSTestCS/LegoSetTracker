# Lego Set Tracker

An app for Windows and Android that keeps an inventory of every LEGO set, part and
minifigure you own. Enter set numbers and it works out the rest.

## Using it

Run `LegoSetTracker.exe`; there is nothing to install. The first start downloads
the parts catalogue (about 18 MB). Windows may warn that the publisher is unknown
because the file is not code-signed: choose **More info**, then **Run anyway**.

- **Sets**: type a set number and press Enter, or paste several at once. If LEGO
  reused a number, you choose which set you have. You can also search by name.
- **Collectible minifigures**: add single figures by the number collectors use, such
  as `col03-12` or `colhp-1`, or by LEGO's (`8803-12`). Type the series alone
  (`col03`) to pick from all of its figures.
- **Value**: the totals above your sets include what they are worth used. For each
  set the app takes the lowest price on [Brick Owl](https://www.brickowl.com/) for a
  complete used copy in a US store. Without one it uses a store in another country
  that ships to the US, then an incomplete copy. Click the link beside the total to
  see which sets that applies to. This needs a Brick Owl API key (Settings); an
  ordinary account is enough. Prices refresh after 12 hours.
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
  [WorldBricks](https://www.worldbricks.com/en/), which opens in your browser.
  Attach a PDF you downloaded to open it in the app like LEGO's own booklets. Fan-designed alternates link
  to Rebrickable, or are listed in the app once you add a free Rebrickable API key
  in Settings.
- **Parts**: everything you own, or every LEGO part. Filter by size, color,
  category, rarity, print, transparency and minifigure use; sort by any column.
  Search accepts names, part numbers, colors and sizes together: `red brick 2x4`,
  `plate 1x*`, `slope 1x2x2/3`. `4x2` and `2x4` mean the same.
- **Minifigures**: a library of every figure you own, grouped into characters. When
  you add a set with a figure that shares its name or its printed face with one in
  the library, the app shows both with their sets and asks whether they are the same
  character: yes, no, or no to all. Close the question to answer later. In the
  library you can rename characters, combine them and take figures out.

- **Move or back up your list**: Settings exports one file with your sets, their
  status and found pieces, and your minifigure characters. Import it on another PC or
  phone, and either add the sets that are missing there or replace the whole list.
  Every import can be undone.

Rarity is the number of LEGO sets ever released that contain the part in that
color, including inside minifigures.

## Android

The Android version works without the internet: it has no permission to use it. It
needs Android 8 or newer and is made for small phones such as the BLU B130DL.

Copy `LegoSetTracker.apk` to the phone and open it. Android asks once to allow
installing apps from that source.

It has the same sets, parts, minifigures, statuses and attached PDFs. What differs:

- The parts catalogue is inside the app. Sets released later need a newer APK, which
  installs over the old one and keeps your list.
- Pictures of sets and minifigures come from the PC: export there with **Include
  pictures** checked. Single parts are shown as their color.
- There are no prices, LEGO.com booklets or lists of fan designs. Links open in the
  phone's browser, and attached PDFs in its PDF viewer.
- The two versions do not sync. Export and import to move changes across.

### Where your data is

Your collection, minifigure library and attached PDFs are in
`%APPDATA%\LegoSetTracker`. Copy that folder to back them up. The catalogue and
saved instructions are in `%LOCALAPPDATA%\LegoSetTracker` and can be downloaded
again. API keys are saved in the first folder too, so do not share it. Images load from the internet.

## Limits

- Names and faces come from catalogue descriptions. Blank heads and descriptions such
  as "Man, Blue Jacket" are not treated as a shared face or name.
- The value is an estimate from asking prices on Brick Owl. It does not depend on a
  set's status here, and it leaves out shipping and tax.
- Part totals are what each set contained when new, even while a set is Incomplete.
- Sizes come from part names, because the catalogue has no size field. Parts
  without a size in their name (most minifigure parts, for example) are not found
  by size searches.

## Building

For Android, run `./build-android.sh`; its first lines list what it needs. For
Windows:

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
| `characters.go`, `characters_api.go` | Minifigure library and matching |
| `collectible.go` | Collectors' numbers for minifigure series |
| `prices.go` | Brick Owl prices |
| `attachments.go` | PDFs attached to sets |
| `instructions.go` | LEGO.com booklets and Rebrickable alternates |
| `transfer.go` | Export and import |
| `pack.go` | The catalogue in the form the phone carries |
| `app.go`, `server.go` | Startup, catalogue updates, local API |
| `window_windows.go` | The app window (WebView2) |
| `android.go`, `android/` | Library and window of the Android app |
| `web/` | The interface |
| `third_party/go-webview2/` | The window library, with a fix described in `webviewloader/module.go` |

Set, part and minifigure data and images are from
[Rebrickable](https://rebrickable.com/). LEGO® is a trademark of the LEGO Group,
which does not sponsor, authorize or endorse this app.
