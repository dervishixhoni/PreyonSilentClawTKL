// Package kb talks to the PREYON Silent Claw TKL (VID:PID 05AC:024F).
//
// Protocol (reverse-engineered from the vendor's DeviceDriver.exe 1.0.0.6):
//
// Wired USB: 64-byte feature reports (report ID 0) on the vendor interface
// (usage page 0xFF13). A command is a transaction:
//
//	04 18            begin
//	04 <cmd> ...     command header
//	<64-byte data>   payload, usually terminated by aa 55
//	04 02            end
//	04 f0            (some commands) commit
//
// 2.4 GHz dongle: one 33-byte output report on the vendor interface
// (usage page 0xFF60, 32-byte reports):
//
//	00 <cmd> 10 00 <payload[0:28]> <checksum>
//
// The payload is the same as the wired data packet. The checksum is the low
// byte of the sum of all bytes. The keyboard echoes <cmd> 10 00 as an ACK;
// while it sleeps the dongle stays silent, so the command is retried.
package kb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/hidraw"
)

const (
	VID = 0x05AC
	PID = 0x024F

	usagePageWired  = 0xFF13 // 64-byte feature/in/out reports
	usagePageDongle = 0xFF60 // 32-byte in/out reports (dongle), 64-byte on another iface
	usagePageScreen = 0xFF68 // wired only: 4096-byte output reports (TFT data)

	cmdDelay   = 35 * time.Millisecond // <cmd_delaytime value="35"/> in the vendor layout
	ackTimeout = time.Second           // wired: max wait for the keyboard to process a step
)

type Mode int

const (
	Wired Mode = iota
	Dongle
)

func (m Mode) String() string {
	if m == Dongle {
		return "2.4G dongle"
	}
	return "wired USB"
}

// Command is one logical keyboard command.
type Command struct {
	Name        string
	WiredCmd    byte
	WiredHeader map[int]byte // extra bytes in the "04 <cmd>" header packet
	Data        [64]byte     // wired data packet; dongle payload is Data[0:28]
	DongleCmd   byte
	DongleData  *[64]byte // override payload for the dongle if it differs
	Commit      bool      // send "04 f0" after "04 02" (wired)
}

type Keyboard struct {
	Mode   Mode
	Info   hidraw.Info
	dev    *hidraw.Device
	DryRun bool          // log packets instead of sending them
	Wait   time.Duration // dongle: how long to keep retrying until ACK

	// Log receives packet-level debug output (nil: discarded).
	Log func(format string, a ...any)
	// OnWait is called once when the keyboard does not answer over the dongle
	// (usually asleep: pressing a key wakes it up). nil: ignored.
	OnWait func()
}

// Devices lists all hidraw interfaces of the keyboard.
func Devices() ([]hidraw.Info, error) { return hidraw.Enumerate(VID, PID) }

// Open finds the control interface and opens it. path may force a hidraw node.
func Open(path string) (*Keyboard, error) {
	infos, err := Devices()
	if err != nil {
		return nil, err
	}
	if len(infos) == 0 {
		return nil, errors.New("keyboard not found (05AC:024F). Is it connected, and is hid_apple loaded?")
	}
	k := &Keyboard{Wait: 60 * time.Second}
	// The mode comes from the interface actually used: with the cable and the
	// dongle both plugged in, the cable is preferred (it can also upload the
	// screen), whichever hidraw node happens to be listed first.
	found := false
	if path != "" {
		for _, i := range infos {
			if i.Path == path {
				k.Info, found = i, true
				if isDongle(i) {
					k.Mode = Dongle
				}
				break
			}
		}
	} else {
		for _, i := range infos {
			if !isDongle(i) && i.UsagePage() == usagePageWired {
				k.Info, found = i, true
				break
			}
		}
		if !found {
			// dongle: the 0xFF60 interface with 32-byte reports (iface 3); iface 4 is 64-byte
			for _, i := range infos {
				if isDongle(i) && i.UsagePage() == usagePageDongle && reportCount(i.Descriptor) == 32 {
					k.Info, found, k.Mode = i, true, Dongle
					break
				}
			}
		}
	}
	if !found && path != "" {
		return nil, fmt.Errorf("%s is not an interface of the keyboard", path)
	}
	if !found {
		return nil, errors.New("no control interface found for the cable or the dongle")
	}
	return k, nil
}

// isDongle reports whether an interface belongs to the 2.4G receiver.
func isDongle(i hidraw.Info) bool { return strings.Contains(i.Product, "2.4G") }

// reportCount returns the first Report Count value in a descriptor.
func reportCount(d []byte) int {
	for len(d) > 0 {
		size := int(d[0] & 3)
		if size == 3 {
			size = 4
		}
		if len(d) < 1+size {
			return 0
		}
		if d[0]&0xfc == 0x94 {
			v := 0
			for k := 0; k < size; k++ {
				v |= int(d[1+k]) << (8 * k)
			}
			return v
		}
		d = d[1+size:]
	}
	return 0
}

func (k *Keyboard) Close() {
	if k.dev != nil {
		k.dev.Close()
	}
}

func (k *Keyboard) open() error {
	if k.dev != nil || k.DryRun {
		return nil
	}
	d, err := hidraw.Open(k.Info.Path)
	if err != nil {
		return fmt.Errorf("%w (run 'sudo preyon setup-udev' once)", err)
	}
	k.dev = d
	return nil
}

func (k *Keyboard) logf(format string, a ...any) {
	if k.Log != nil {
		k.Log(format, a...)
	}
}

// Send runs a command over the current transport.
func (k *Keyboard) Send(ctx context.Context, c Command) error {
	return k.SendFunc(ctx, func() Command { return c })
}

// SendFunc is like Send but rebuilds the command on every dongle retry
// (used for time sync so a delayed ACK still sets the current time).
func (k *Keyboard) SendFunc(ctx context.Context, build func() Command) error {
	if err := k.open(); err != nil {
		return err
	}
	if k.Mode == Dongle {
		return k.sendDongle(ctx, build)
	}
	return k.sendWired(ctx, build())
}

// feature sends one 64-byte feature report. With ack set, it then polls the
// feature report until the keyboard marks it processed: the firmware echoes
// the report and sets byte 3 of the data (report byte 4) to 01 once done.
// Sending the next step before that makes the keyboard drop the command.
func (k *Keyboard) feature(data []byte, ack bool) error {
	buf := make([]byte, 65)
	copy(buf[1:], data)
	k.logf("SET_FEATURE % x", buf)
	if k.DryRun {
		return nil
	}
	if err := k.dev.SetFeature(buf); err != nil {
		return fmt.Errorf("set feature: %w", err)
	}
	time.Sleep(cmdDelay)
	if !ack {
		return nil
	}
	deadline := time.Now().Add(ackTimeout)
	for {
		resp := make([]byte, 65)
		if err := k.dev.GetFeature(resp); err != nil {
			return fmt.Errorf("get feature: %w", err)
		}
		if resp[1] == buf[1] && resp[2] == buf[2] {
			switch resp[4] {
			case 0x01:
				k.logf("ACK         % x", resp[:12])
				return nil
			case 0xff:
				k.logf("NAK         % x", resp[:12])
				return fmt.Errorf("%w for command %02x %02x", errNAK, buf[1], buf[2])
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no ACK from keyboard for command %02x %02x (last reply % x)", buf[1], buf[2], resp[1:12])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// errNAK: the keyboard marked a step as failed (ff). This happens
// intermittently on the first command after the keyboard has been idle;
// repeating the whole transaction works.
var errNAK = errors.New("keyboard rejected the command (NAK)")

const wiredAttempts = 3

func (k *Keyboard) sendWired(ctx context.Context, c Command) error {
	var err error
	for attempt := 1; attempt <= wiredAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err = k.sendWiredOnce(c); !errors.Is(err, errNAK) {
			return err
		}
		k.logf("retrying (%d/%d): %v", attempt, wiredAttempts, err)
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

func (k *Keyboard) sendWiredOnce(c Command) error {
	hdr := make([]byte, 64)
	hdr[0], hdr[1] = 0x04, c.WiredCmd
	for i, v := range c.WiredHeader {
		hdr[i] = v
	}
	if err := k.feature([]byte{0x04, 0x18}, true); err != nil {
		return err
	}
	if err := k.feature(hdr, true); err != nil {
		return err
	}
	if err := k.feature(c.Data[:], false); err != nil {
		return err
	}
	if err := k.feature([]byte{0x04, 0x02}, true); err != nil {
		return err
	}
	if c.Commit {
		return k.feature([]byte{0x04, 0xf0}, false)
	}
	return nil
}

func (k *Keyboard) dongleFrame(c Command) []byte {
	data := c.Data
	if c.DongleData != nil {
		data = *c.DongleData
	}
	buf := make([]byte, 33)
	buf[1], buf[2], buf[3] = c.DongleCmd, 0x10, 0x00
	copy(buf[4:32], data[:28])
	var sum byte
	for _, b := range buf {
		sum += b
	}
	buf[32] = sum
	return buf
}

func (k *Keyboard) sendDongle(ctx context.Context, build func() Command) error {
	buf := k.dongleFrame(build())
	if k.DryRun {
		k.logf("WRITE % x", buf)
		return nil
	}
	k.dev.Drain()
	deadline := time.Now().Add(k.Wait)
	warned := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		buf = k.dongleFrame(build())
		k.logf("WRITE % x", buf)
		if err := k.dev.Write(buf); err != nil {
			return fmt.Errorf("write: %w", err)
		}
		until := time.Now().Add(time.Second)
		for time.Now().Before(until) {
			resp, err := k.dev.Read(time.Until(until))
			if err != nil {
				return fmt.Errorf("read: %w", err)
			}
			if resp == nil {
				break
			}
			k.logf("READ  % x", resp)
			if len(resp) >= 3 && resp[0] == buf[1] && resp[1] == buf[2] && resp[2] == buf[3] {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no ACK from keyboard within %s (asleep? press a key on it)", k.Wait)
		}
		if !warned {
			if k.OnWait != nil {
				k.OnWait()
			}
			warned = true
		}
	}
}
