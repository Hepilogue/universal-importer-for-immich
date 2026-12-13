# Universal Importer for Immich

*[Français](README.fr.md)*

A Windows app to upload your photos and videos to an
[Immich](https://immich.app) server, without the command line: Google Photos,
iCloud, Facebook and Messenger, Instagram, Picasa, plain folders, or another
Immich server.

![Universal Importer for Immich](docs/screenshot-light.png)

It is built on [immich-go](https://github.com/simulot/immich-go), Simulot's
command-line tool, which does most of the work. The app gives it a window and
adds what immich-go does not do on its own: Facebook and Instagram exports,
the list of failed files with the reason for each, and an API key check.

> Independent project, not affiliated with Immich, FUTO or immich-go.

## Install

1. Download the `.zip` of the latest version from *Releases*.
2. Extract it anywhere, then run `Universal-Importer-for-Immich.exe`.

Nothing else to install. `immich-go.exe` ships next to it and must stay in the
same folder. It is deliberately not hidden inside the exe: a program that
drops another one and runs it looks like a virus.

- **WebView2**: the window uses Microsoft Edge WebView2, already part of
  Windows 11 and of any up-to-date Windows 10. If it is missing, the app opens
  Microsoft's download page.
- **SmartScreen**: the exe is not signed, so Windows may show "Windows
  protected your PC" the first time. Click *More info*, then *Run anyway*.

## Use

1. **Immich server**: your server's address and an API key. "Open API
   keys…" opens the Immich page where keys are created. "Test connection"
   checks the address, the key and its permissions. "Save…" keeps a server
   under a name, to switch servers in one click.
2. **What to upload**: pick the source, then add the folders or `.zip`
   files. You can also drag them onto the window.
3. **Options**: albums, tags, filters, HEIC/JPEG or RAW/JPEG pairs… Hover the
   small ⓘ of an option to see what it does.
4. Turn on **Dry run** for a first try: everything is checked, nothing is
   uploaded.
5. **Upload to Immich**. The computer does not go to sleep during the upload,
   and the taskbar button shows the progress.

Uploading again never creates duplicates: what is already in Immich is
skipped. You can stop and resume whenever you like.

**At the end**, a summary shows what was uploaded, what was already on the
server, and the errors. If there were errors, the list of failed files opens
by itself. It groups them by reason and explains each one in plain words:
file too large for Cloudflare, server unreachable, unreadable file… A button
shows each file in Explorer.

## Sources

| Source | What to add |
|---|---|
| Folder | One or more folders, or `.zip` files |
| Google Photos | All the `takeout-*.zip` files together, or their extracted folder |
| iCloud | The export from privacy.apple.com |
| Picasa | A folder with its `.picasa.ini` files |
| Facebook + Messenger | All the `.zip` files of the export, HTML or JSON |
| Instagram + messages | The export's `.zip`, HTML or JSON |
| Another Immich server | Its address and an API key: photos are copied from one server to the other |

### Facebook and Instagram

These exports strip the date from the photos: it only remains in the HTML
pages or JSON files that come with them. The app reads those, then prepares
a temporary copy of the photos and videos with their real date, caption,
location and albums. immich-go uploads that copy, which is deleted after a
successful upload. Plan for about the size of the export's photos on drive
`C:`.

- Add **all** the `.zip` files of a Facebook export at once: Facebook splits
  large exports, and the photos of one zip are often described in another.
- Photos and videos from conversations (Messenger, Instagram direct
  messages) are included, with one album per conversation and "Sent by …" in
  the description.
- GIFs, stickers, voice messages and attachments are left out.

## Privacy

- Everything happens between your computer and your Immich server. No other
  service is contacted, except GitHub at startup, to read the latest version
  number. You can turn that off in the "Advanced" tab.
- API keys are encrypted with your Windows account (DPAPI) in
  `%AppData%\UniversalImporterForImmich\settings.json`. They are passed to
  immich-go through environment variables, never on the command line.
- Logs are in `%LocalAppData%\UniversalImporterForImmich\logs`.

## Good to know

- **Français / English**: the button at the bottom left switches the
  language. On first launch, it follows Windows.
- **Admin key**: by default, Immich's jobs (thumbnails, faces…) are paused
  during the upload, which needs an administrator key. If your key is not
  one, fill in an admin key, or turn the option off under "Advanced".
- **Stop** lets immich-go finish the current files cleanly. "Force stop"
  cuts it off; the app then resumes the Immich jobs it had paused.

## The bundled immich-go

The bundled `immich-go.exe` is version **0.32.0**, built from source with two
fixes that upstream has merged but not released yet:

- [immich-go#1391](https://github.com/simulot/immich-go/pull/1391): a file
  already on the server could be counted as an error
  (`io: read/write on closed pipe`) and stop the whole upload;
- [immich-go#1416](https://github.com/simulot/immich-go/pull/1416): a file
  found twice in the same upload made Immich refuse a whole batch of the
  album (`400 Bad Request`, `Invalid UUID`): up to 50 photos were left out
  of their album.

The fixes are in `immich-go-patches/`. As soon as an official release
includes them, that release will ship unchanged.

To use another immich-go, replace `immich-go.exe` next to the app: the
"Advanced" tab tells which one runs.

## Build

From Linux, or anywhere with Go 1.26, without CGO:

```bash
./build.sh                                  # immich-go 0.32.0, patched
IMMICH_GO_VERSION=v0.33.0 ./build.sh        # an official release, downloaded and verified
APP_VERSION=1.0.0 GITHUB_REPOSITORY=owner/repo ./build.sh
```

The script builds immich-go from its tag, checked against its commit, with
the fixes in `patches/`. It then runs the checks and tests, generates the
icon and manifest (`go-winres`), and produces
`dist/Universal-Importer-for-Immich-win-x64/` and its `.zip`.

The interface is an HTML page (`ui/index.html`, embedded in the exe) shown by
[go-webview2](https://github.com/jchv/go-webview2).

## License

AGPL-3.0, like immich-go (see `LICENSE`). immich-go is the work of its
authors; its source code is at <https://github.com/simulot/immich-go>.
