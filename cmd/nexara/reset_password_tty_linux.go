//go:build linux

package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// The terminal handling of reset-password, through termios as golang.org/x/term does it:
// that module is not a dependency of Nexara, and golang.org/x/sys already is.

// stdinIsTerminal says whether standard input is a terminal: only one answers TCGETS.
func stdinIsTerminal() bool {
	_, err := unix.IoctlGetTermios(unix.Stdin, unix.TCGETS)
	return err == nil
}

// withoutEcho runs read while the terminal on standard input does not echo what is
// typed, and puts the terminal back afterwards, or on SIGINT or SIGTERM, which end
// the command. Echo goes off with TCSETSF, which discards what was typed and not yet
// read: typed ahead of a prompt, it was echoed.
func withoutEcho(read func() (string, error)) (string, error) {
	saved, err := unix.IoctlGetTermios(unix.Stdin, unix.TCGETS)
	if err != nil {
		return "", fmt.Errorf("read the terminal's settings: %w", err)
	}
	quiet := *saved
	quiet.Lflag &^= unix.ECHO
	quiet.Lflag |= unix.ICANON | unix.ISIG
	quiet.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(unix.Stdin, unix.TCSETSF, &quiet); err != nil {
		return "", fmt.Errorf("turn the terminal's echo off: %w", err)
	}
	restore := func() { _ = unix.IoctlSetTermios(unix.Stdin, unix.TCSETS, saved) }

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-signals:
			restore()
			fmt.Fprintln(os.Stderr)
			os.Exit(130)
		case <-done:
		}
	}()
	defer func() {
		signal.Stop(signals)
		close(done)
		restore()
	}()
	return read()
}
