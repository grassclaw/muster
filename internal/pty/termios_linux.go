//go:build linux

/*
Copyright 2026 The muster Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package pty

import (
	"syscall"
	"unsafe"
)

const (
	linuxTCGETS uintptr = 0x5401
	linuxTCSETS uintptr = 0x5402
)

// State stores saved terminal attributes for restoration on exit.
type State struct {
	termios syscall.Termios
}

// IsTerminal reports whether fd refers to a terminal device.
func IsTerminal(fd uintptr) bool {
	var t syscall.Termios
	return ioctlPtr(fd, linuxTCGETS, unsafe.Pointer(&t)) == nil
}

// GetSize returns the current rows and columns of the terminal at fd.
func GetSize(fd uintptr) (rows, cols int, err error) {
	var ws Winsize
	if err := ioctlPtr(fd, linuxTIOCGWINSZ, unsafe.Pointer(&ws)); err != nil {
		return 0, 0, err
	}
	return int(ws.Rows), int(ws.Cols), nil
}

// MakeRaw places fd into raw mode and returns the prior state for Restore.
func MakeRaw(fd uintptr) (*State, error) {
	var old syscall.Termios
	if err := ioctlPtr(fd, linuxTCGETS, unsafe.Pointer(&old)); err != nil {
		return nil, err
	}

	raw := old
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0

	if err := ioctlPtr(fd, linuxTCSETS, unsafe.Pointer(&raw)); err != nil {
		return nil, err
	}
	return &State{termios: old}, nil
}

// Restore restores previously saved terminal attributes on fd.
func Restore(fd uintptr, s *State) error {
	if s == nil {
		return nil
	}
	return ioctlPtr(fd, linuxTCSETS, unsafe.Pointer(&s.termios))
}
