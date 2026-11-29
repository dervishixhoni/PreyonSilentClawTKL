package udev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallMergesAndDropsLegacyRule(t *testing.T) {
	p := filepath.Join(t.TempDir(), "70-test.rules")
	legacy := `KERNEL=="hidraw*", ATTRS{idVendor}=="05ac", ATTRS{idProduct}=="024f", TAG+="uaccess"`
	if err := os.WriteFile(p, []byte(legacy+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wired, _ := Rule(USBDevice{VendorID: "05ac", ProductID: "024f", Product: "Silent Claw TKL"})
	dongle, _ := Rule(USBDevice{VendorID: "05ac", ProductID: "024f", Product: "Silent Claw TKL-2.4G"})

	added, removed, err := Install(p, []string{wired})
	if err != nil || len(added) != 1 || len(removed) != 1 || removed[0] != legacy {
		t.Fatalf("first install: added=%v removed=%v err=%v", added, removed, err)
	}
	added, removed, err = Install(p, []string{dongle})
	if err != nil || len(added) != 1 || len(removed) != 0 {
		t.Fatalf("second install: added=%v removed=%v err=%v", added, removed, err)
	}
	added, _, _ = Install(p, []string{wired})
	if len(added) != 0 {
		t.Fatalf("re-install added %v", added)
	}
	b, _ := os.ReadFile(p)
	got := string(b)
	if strings.Contains(got, legacy+"\n") || !strings.Contains(got, wired) || !strings.Contains(got, dongle) {
		t.Fatalf("unexpected file:\n%s", got)
	}
}

func TestRuleRejectsOddCharacters(t *testing.T) {
	if _, err := Rule(USBDevice{VendorID: "05ac", ProductID: "024f", Product: `x" RUN+="/bin/sh`}); err == nil {
		t.Fatal("expected error for quote in product name")
	}
}
