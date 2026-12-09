package kb

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/hidraw"
)

const screenChunk = 4096

// UploadScreen sends an encoded screen blob (see package screen). Wired only.
// Vendor app: 0x422b50.
//
//	ctrl: 04 18
//	ctrl: 04 72, [2]=slot, [8:10]=number of 4 KiB chunks (LE)
//	data: each chunk as one 4096-byte output report on the 0xFF68 interface
//	ctrl: 04 02
//
// If ctx is cancelled, the upload stops after the current chunk and the end
// step is sent (the keyboard does not acknowledge it). The keyboard then stays
// on its upload screen until a complete upload follows, so callers should
// upload something small afterwards; the returned error wraps context.Canceled.
func (k *Keyboard) UploadScreen(ctx context.Context, blob []byte, slot byte, progress func(done, total int)) error {
	if k.Mode != Wired {
		return errors.New("screen upload only works over the USB cable (the vendor app disables it for 2.4G)")
	}
	if len(blob)%screenChunk != 0 {
		return fmt.Errorf("blob size %d is not a multiple of %d", len(blob), screenChunk)
	}
	var data hidraw.Info
	infos, err := Devices()
	if err != nil {
		return err
	}
	for _, i := range infos {
		if !isDongle(i) && i.UsagePage() == usagePageScreen {
			data = i
		}
	}
	if data.Path == "" {
		return errors.New("screen data interface (usage page 0xFF68) not found")
	}
	if err := k.open(); err != nil {
		return err
	}
	var dev *hidraw.Device
	if !k.DryRun {
		if dev, err = hidraw.Open(data.Path); err != nil {
			return err
		}
		defer dev.Close()
		dev.Drain()
	}

	chunks := len(blob) / screenChunk
	hdr := make([]byte, 64)
	hdr[0], hdr[1], hdr[2] = 0x04, 0x72, slot
	hdr[8], hdr[9] = byte(chunks), byte(chunks>>8)
	if err := k.feature([]byte{0x04, 0x18}, true); err != nil {
		return err
	}
	if err := k.feature(hdr, true); err != nil {
		return err
	}
	k.logf("data interface %s, %d chunks", data.Path, chunks)
	for c := 0; c < chunks; c++ {
		if ctx.Err() != nil {
			k.abortUpload("cancel")
			return fmt.Errorf("upload cancelled after %d of %d chunks: %w", c, chunks, ctx.Err())
		}
		report := make([]byte, 1+screenChunk)
		copy(report[1:], blob[c*screenChunk:])
		if k.DryRun {
			continue
		}
		if err := dev.Write(report); err != nil {
			k.abortUpload("error")
			return fmt.Errorf("chunk %d: %w", c, err)
		}
		// the app waits up to 300 ms for an input report after each chunk
		resp, err := dev.Read(300 * time.Millisecond)
		if err != nil {
			k.abortUpload("error")
			return fmt.Errorf("chunk %d reply: %w", c, err)
		}
		if resp == nil {
			k.logf("chunk %d: no reply", c)
		} else {
			k.logf("chunk %d: reply % x", c, resp[:min(len(resp), 16)])
		}
		if progress != nil {
			progress(c+1, chunks)
		}
	}
	return k.feature([]byte{0x04, 0x02}, true)
}

// abortUpload sends the end step after an interrupted transfer so the keyboard
// leaves its upload screen if it can. Best effort: the keyboard does not
// acknowledge it, and after an unplug the write fails too.
func (k *Keyboard) abortUpload(why string) {
	if err := k.feature([]byte{0x04, 0x02}, false); err != nil {
		k.logf("end after %s: %v", why, err)
	}
}
