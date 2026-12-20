//go:build !linux

package main

import (
	"errors"
	"os"
)

// This build cannot turn a terminal's echo off (the image is Linux), so it reads a
// password only from a pipe or a file, never from a terminal or another device.

func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err != nil || fi.Mode()&os.ModeCharDevice != 0
}

func withoutEcho(func() (string, error)) (string, error) {
	return "", errors.New("standard input is a terminal, and this build cannot hide what is typed there: pipe the new password in instead")
}
