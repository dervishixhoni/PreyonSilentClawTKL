package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const barWidth = 30

// progressBar draws "[████░░░░]  45%  272/601 chunks" in place on a terminal.
// On anything else (pipe, log file) it prints a plain line every 10% instead.
type progressBar struct {
	w        io.Writer
	terminal bool
	lastStep int
}

func newProgressBar(f *os.File) *progressBar {
	st, err := f.Stat()
	return &progressBar{w: f, terminal: err == nil && st.Mode()&os.ModeCharDevice != 0, lastStep: -1}
}

func (p *progressBar) update(done, total int) {
	pct := done * 100 / total
	if !p.terminal {
		if step := pct / 10; step != p.lastStep {
			p.lastStep = step
			fmt.Fprintf(p.w, "%3d%%  %d/%d chunks\n", pct, done, total)
		}
		return
	}
	filled := done * barWidth / total
	fmt.Fprintf(p.w, "\r[%s%s] %3d%%  %d/%d chunks",
		strings.Repeat("█", filled), strings.Repeat("░", barWidth-filled), pct, done, total)
}

// finish ends the bar's line so the next output starts on a fresh line.
func (p *progressBar) finish() {
	if p.terminal {
		fmt.Fprintln(p.w)
	}
}
