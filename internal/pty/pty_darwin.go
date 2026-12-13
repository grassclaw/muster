//go:build darwin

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
	"bytes"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func openPair() (*os.File, *os.File, string, error) {
	masterFD, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, "", fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master := os.NewFile(uintptr(masterFD), "/dev/ptmx")

	if err := ioctlPtr(master.Fd(), syscall.TIOCPTYGRANT, nil); err != nil {
		_ = master.Close()
		return nil, nil, "", fmt.Errorf("TIOCPTYGRANT: %w", err)
	}
	if err := ioctlPtr(master.Fd(), syscall.TIOCPTYUNLK, nil); err != nil {
		_ = master.Close()
		return nil, nil, "", fmt.Errorf("TIOCPTYUNLK: %w", err)
	}

	var buf [128]byte
	if err := ioctlPtr(master.Fd(), syscall.TIOCPTYGNAME, unsafe.Pointer(&buf[0])); err != nil {
		_ = master.Close()
		return nil, nil, "", fmt.Errorf("TIOCPTYGNAME: %w", err)
	}
	if idx := bytes.IndexByte(buf[:], 0); idx >= 0 {
		slaveName := string(buf[:idx])
		slaveFD, err := syscall.Open(slaveName, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
		if err != nil {
			_ = master.Close()
			return nil, nil, "", fmt.Errorf("open slave %s: %w", slaveName, err)
		}
		return master, os.NewFile(uintptr(slaveFD), slaveName), slaveName, nil
	}

	_ = master.Close()
	return nil, nil, "", fmt.Errorf("TIOCPTYGNAME returned unterminated path")
}

func setWinsize(fd uintptr, ws Winsize) error {
	return ioctlPtr(fd, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
}

func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}
