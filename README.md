# PreyonSilentClawTKL

Linux CLI (`preyon`) and GTK app (`preyon-gtk`) for the **PREYON Silent Claw TKL** keyboard,
replacing the vendor's Windows-only "PREYONSilentClawTkl Driver" app. Works over the **USB cable**
and the **2.4 GHz dongle** (not Bluetooth). Written in Go; the CLI has no cgo and no dependencies
and talks to `/dev/hidraw*` directly, the GUI uses GTK 4 and libadwaita through gotk4.

The protocol was reverse-engineered from the vendor app (DeviceDriver.exe 1.0.0.6). This project is
not affiliated with or endorsed by PREYON / Harpros Sp. z o.o.

## Install

### Arch Linux and Manjaro

Every release is published to a signed pacman repository. Add it once per machine (trusts the
signing key in `packaging/arch/preyon.gpg` and adds `[preyon]` to `/etc/pacman.conf`, keeping a
backup), then install; updates come with `pacman -Syu`:

    git clone https://github.com/dervishixhoni/PreyonSilentClawTKL
    PreyonSilentClawTKL/scripts/add-pacman-repo.sh
    sudo pacman -Sy preyon preyon-gtk        # or just one of them

`scripts/add-pacman-repo.sh --remove` takes the repository and key out again. To build the packages
yourself instead: `cd packaging/arch && makepkg -si`.

### Other distributions

Download `preyon-<version>-linux-amd64.tar.gz` from Releases, or build it yourself (Go 1.27+):

    make build            # -> ./preyon
    scripts/build.sh      # -> dist/preyon-<version>-linux-amd64.tar.gz

### Keyboard access

Allow your user to access the keyboard without sudo (once, with the keyboard connected; use
`./preyon` for a downloaded or self-built binary):

    sudo preyon setup-udev

This reads the vendor ID, product ID and product name the connected keyboard reports on the USB
bus and writes a matching rule to `/etc/udev/rules.d/70-preyon-silentclaw.rules`, then reloads udev.
The cable and the dongle report different product names, so run it once in each mode; existing
rules are kept. `preyon setup-udev -print` shows the rule without installing it.

The keyboard identifies itself as an Apple keyboard (`05AC:024F`), so the kernel's `hid_apple`
module must be loadable. If `preyon devices` finds nothing right after a kernel update, reboot.

## GTK app

`preyon-gtk` has the same features as the CLI: connection status, clock sync, lighting, settings,
and screen upload with a live preview, frame options, progress and cancel. The lighting page
shows an animated keyboard with the selected effect before you apply it (an approximation of the
firmware's animation; click keys to try the reactive effects), and the screen page reopens the
last image with its options. It shows a banner when
the keyboard is missing or your user lacks access, with a button that installs the udev rule
through the system's admin prompt (polkit).

Build and install it for your user (needs a C compiler and the GTK 4 + libadwaita development
files, e.g. `gtk4 libadwaita` on Arch/Manjaro, `gtk4-devel libadwaita-devel` on Fedora). The first
build compiles the GTK bindings and takes several minutes:

    make install-gtk          # ~/.local/bin/preyon-gtk + desktop entry + icon
    scripts/install-gtk.sh --uninstall

The CLI and the GUI can run at the same time: a lock file (`$XDG_RUNTIME_DIR/preyon.lock`, or
`~/.cache/preyon/preyon.lock` when that is unset) makes one wait while the other talks to the
keyboard, since interleaved commands would be dropped. `preyon -version` prints the version.

## Usage

    preyon devices                              # list interfaces and detected mode
    preyon time                                 # sync the screen clock to local time
    preyon light -list                          # effect names
    preyon light -mode static -color ff0000     # solid red
    preyon light -mode breath -colorful -speed 5
    preyon light off
    preyon settings -sleep 5m -win-lock on
    preyon screen picture.png                   # USB cable only
    preyon screen -fit cover animation.gif

Global flags go before the command:

| Flag | Meaning |
|---|---|
| `-v` | print the raw packets |
| `-n` | dry run: print packets, send nothing |
| `-device /dev/hidrawN` | force a hidraw node instead of auto-detecting |
| `-wait 60s` | 2.4G: how long to keep retrying while the keyboard is asleep |

Run `preyon <command> -h` for each command's flags.

**State:** the keyboard has no known command to read its settings back, and every write replaces
all fields of that command. `light` and `settings` therefore remember the last values sent in
`~/.config/preyon/state.json` and only change the flags you pass.

**2.4G:** when the keyboard is asleep the dongle drops commands silently. `preyon` retries until
the keyboard acknowledges; press any key on it to wake it up.

## Screen images and GIFs

The 160x96 screen can only be written over the USB cable. Flags go before the file name.

| Flag | Meaning |
|---|---|
| `-fit contain\|cover\|stretch` | letterbox (default), crop to fill, or stretch |
| `-preview out.gif` | write exactly what would be uploaded (scaled, re-timed, RGB565 colours) and exit; no keyboard needed |
| `-fps N` | resample to N frames per second, keeping the loop length |
| `-max-frames N` | keep at most N evenly spaced frames (keyboard limit 255), keeping the loop length |
| `-delay MS`, `-force-delay` | delay for still images, or for every GIF frame |

Uploads run at about 150 ms per 4 KiB chunk, roughly 1.1 s per frame, so a 255-frame GIF takes
close to 5 minutes. `-fps` and `-max-frames` cut that down; `-preview` shows the frame count and
estimated time. Frame delays are stored in 2 ms steps between 2 and 510 ms.

Ctrl+C during an upload stops it and then uploads just the first frame (about 1 s): an
interrupted transfer otherwise leaves the keyboard stuck on its upload screen until a complete
upload follows. If that recovery is skipped with a second Ctrl+C, run any `preyon screen` upload.

    preyon screen -preview check.gif -fps 12 long.gif   # inspect first
    preyon screen -fps 12 long.gif

## Restoring the stock screen animation

The factory animation ships inside the official installer, not in this repository. To extract it:

    innoextract "PREYONSilentClawTkl Driver-1.0.0.6.exe"
    preyon screen app/gif/PREYONSilentClawTkl/0.gif

`go run ./tools/testpattern assets/testpattern.png` generates an image for checking orientation
and colours (yellow square top-left; red/green top, blue/white bottom).

## Protocol

USB `05AC:024F`. All values in hex.

**USB cable:** 64-byte feature reports (report ID 0) on the vendor interface with usage page
`FF13`. Each command is a transaction:

    04 18              begin
    04 <cmd> ...       command header
    <64-byte payload>  usually terminated by aa 55
    04 02              end
    04 f0              commit (some commands)

After each `04 xx` control step the host must read the feature report back until the keyboard
marks it processed (byte 3 of the data becomes `01`); the payload packet is not acknowledged.
Sending the next step earlier makes the keyboard silently drop the whole command. A reply of `ff`
instead of `01` means the step failed; it happens now and then on the first command after the
keyboard has been idle, and repeating the whole transaction works (`preyon` retries up to 3 times).
The settings payload ends with `aa 55` at [62] on the cable, like the clock.

**2.4G dongle:** one 33-byte output report on the interface with usage page `FF60` and 32-byte
reports: `00 <cmd> 10 00 <payload[0:28]> <checksum>`. The checksum is the low byte of the sum of
all bytes. The keyboard acknowledges by echoing `<cmd> 10 00`.

| Command | Cable | 2.4G | Payload |
|---|---|---|---|
| Clock | `28` (header `[8]=01`) | `0c` | `00 01 5a YY MM DD hh mm ss 00 weekday` (Sunday = 0), `aa 55` at [62] on the cable, at [14] on 2.4G |
| Lighting | `13` (header `[8]=01`), then commit | `05` | `mode R G B 0 0 0 0 colorful brightness speed direction`, `aa 55` at [14] |
| Settings | `17` (header `[2]=01 [8]=01`) | `07` | `00 01 no_alt_tab no_alt_f4 no_win fn_toggle sleep 00 response`, `aa 55` at [62] on the cable, at [14] on 2.4G; sleep: 0 off, 1 1 min, 2 5 min, 3 30 min |
| Screen | `72` (header `[2]=slot [8:10]=chunks`) | n/a | data as 4096-byte output reports on the `FF68` interface |

Lighting modes: 0 off, 1 rolling, 2 rotating, 3 explode, 4 launch, 5 ripples, 6 flowing,
7 pulsating, 8 tilt, 9 shuttle, 10 static, 11 single-on, 12 single-off, 13 glittering, 14 falling,
15 colourful, 16 breath, 17 spectrum, 18 outward, 19 scrolling (`preyon light -list`).

Screen data: byte 0 = frame count (max 255), bytes 1..N = per-frame delay in 2 ms units,
`FF` padding to 256 bytes, then 160x96 RGB565 little-endian frames, padded with `FF` to a multiple
of 4096.

More detail is in the package docs of `internal/kb` and `internal/screen`.

## Automated maintenance

`.github/workflows/dependency-maintenance.yml` runs every Monday at 06:00 UTC (or by hand, with a
dry-run option):

- scans every package with `govulncheck`, including the Go standard library;
- updates the Go modules, the `toolchain` line in `go.mod` to the latest Go release, gotk4 and
  gotk4-adwaita to their default branch (their tags lag behind), the pinned GitHub Actions and the
  pinned container images;
- checks each update with `scripts/check.sh` and `scripts/check.sh gtk`, and opens one
  `chore/dependency-updates` PR with everything that passes;
- merges the PR once the `build` workflow passes, by fast-forwarding `main` to the checked commit
  (never through GitHub's merge, so the commit keeps the bot's identity), then pushes the next
  patch version as a lightweight tag, which
  publishes the release and the pacman repository. Updates that only touch CI are merged without
  a release.

Held-back updates and vulnerabilities that no update fixes are tracked in issues labelled
`action-needed`. The workflow needs a `MAINTENANCE_TOKEN` secret: a fine-grained token for this
repository with Contents, Workflows and Pull requests set to read and write.

## License

MIT, see [LICENSE](LICENSE).
