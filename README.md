# PreyonSilentClawTKL

Linux CLI (`preyon`) for the **PREYON Silent Claw TKL** keyboard, replacing parts of the vendor's
Windows-only "PREYONSilentClawTkl Driver" app. Works over the **USB cable** and the **2.4 GHz dongle**
(not Bluetooth). Written in Go, no cgo and no dependencies: it talks to `/dev/hidraw*` directly.

The protocol was reverse-engineered from the vendor app (DeviceDriver.exe 1.0.0.6). This project is
not affiliated with or endorsed by PREYON / Harpros Sp. z o.o.

## Install

Download `preyon-<version>-linux-amd64.tar.gz` from Releases, or build it yourself (Go 1.27+):

    make build            # -> ./preyon
    scripts/build.sh      # -> dist/preyon-<version>-linux-amd64.tar.gz

Allow your user to access the keyboard without sudo (once, with the keyboard connected):

    sudo ./preyon setup-udev

This reads the vendor ID, product ID and product name the connected keyboard reports on the USB
bus and writes a matching rule to `/etc/udev/rules.d/70-preyon-silentclaw.rules`, then reloads udev.
The cable and the dongle report different product names, so run it once in each mode; existing
rules are kept. `preyon setup-udev -print` shows the rule without installing it.

The keyboard identifies itself as an Apple keyboard (`05AC:024F`), so the kernel's `hid_apple`
module must be loadable. If `preyon devices` finds nothing right after a kernel update, reboot.

## Usage

    preyon devices                              # list interfaces and detected mode
    preyon time                                 # sync the screen clock to local time
    preyon light -mode 3 -color ff0000          # effect 3 in red
    preyon light -mode 11 -colorful -speed 5    # effect 11, multicolour, fastest
    preyon light off
    preyon settings -sleep 5m -win-lock on
    preyon screen picture.png                   # USB cable only
    preyon screen animation.gif -fit cover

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

## Status

| Feature | USB cable | 2.4G dongle | Notes |
|---|---|---|---|
| Clock sync (`time`) | ✅ verified | ✅ verified | |
| Lighting effect (`light`) | sent, not yet verified | untested | effect numbers not yet mapped to names |
| System settings (`settings`) | untested | untested | order of the three lock flags and response-level range unverified |
| Screen image/GIF (`screen`) | sent, not yet verified | not supported | the vendor app also disables it for 2.4G; `-bottom-up` / `-swap-bytes` exist in case orientation or colours are wrong |
| Per-key RGB, key remapping | not implemented | | commands identified, payload not decoded |
| Macros, firmware update | not planned | | |

### Restoring the stock screen animation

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

**2.4G dongle:** one 33-byte output report on the interface with usage page `FF60` and 32-byte
reports: `00 <cmd> 10 00 <payload[0:28]> <checksum>`. The checksum is the low byte of the sum of
all bytes. The keyboard acknowledges by echoing `<cmd> 10 00`.

| Command | Cable | 2.4G | Payload |
|---|---|---|---|
| Clock | `28` (header `[8]=01`) | `0c` | `00 01 5a YY MM DD hh mm ss 00 weekday` (Sunday = 0), `aa 55` at [62] on the cable, at [14] on 2.4G |
| Lighting | `13` (header `[8]=01`), then commit | `05` | `mode R G B 0 0 0 0 colorful brightness speed direction`, `aa 55` at [14] |
| Settings | `17` (header `[2]=01 [8]=01`) | `07` | `00 01 lockA lockB lockC fn_toggle sleep 00 response`, `aa 55` at [14] |
| Screen | `72` (header `[2]=slot [8:10]=chunks`) | n/a | data as 4096-byte output reports on the `FF68` interface |

Screen data: byte 0 = frame count (max 255), bytes 1..N = per-frame delay in 2 ms units,
`FF` padding to 256 bytes, then 160x96 RGB565 little-endian frames, padded with `FF` to a multiple
of 4096.

More detail is in the package docs of `internal/kb` and `internal/screen`.

## License

MIT, see [LICENSE](LICENSE).
