//go:build !windows

package main

import (
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
)

// rawTerminal puts this terminal in raw mode (stty raw -echo), so every key
// goes to the stream as typed; restore puts it back as it was.
func rawTerminal() (restore func(), err error) {
	save := exec.Command("stty", "-g")
	save.Stdin = os.Stdin
	was, err := save.Output()
	if err != nil {
		return nil, err
	}
	raw := exec.Command("stty", "raw", "-echo")
	raw.Stdin = os.Stdin
	if err := raw.Run(); err != nil {
		return nil, err
	}
	return func() {
		back := exec.Command("stty", strings.TrimSpace(string(was)))
		back.Stdin = os.Stdin
		_ = back.Run()
	}, nil
}

// termSize is this terminal's size (stty size); 80 by 24 when unknown.
func termSize() (cols, rows int) {
	c := exec.Command("stty", "size")
	c.Stdin = os.Stdin
	out, err := c.Output()
	if err != nil {
		return 80, 24
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return 80, 24
	}
	rows, _ = strconv.Atoi(f[0])
	cols, _ = strconv.Atoi(f[1])
	if cols <= 0 || rows <= 0 {
		return 80, 24
	}
	return cols, rows
}

// watchSize sends this terminal's size whenever it changes (SIGWINCH).
func watchSize() (<-chan [2]int, func()) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGWINCH)
	out := make(chan [2]int, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-sig:
				c, r := termSize()
				select {
				case <-out:
				default:
				}
				out <- [2]int{c, r}
			}
		}
	}()
	return out, func() { signal.Stop(sig); close(done) }
}
