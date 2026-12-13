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
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	linuxTIOCGPTN   uintptr = 0x80045430
	linuxTIOCSPTLCK uintptr = 0x40045431
	linuxTIOCGWINSZ uintptr = 0x5413
	linuxTIOCSWINSZ uintptr = 0x5414
)

func openPair() (*os.File, *os.File, string, error) {
	masterFD, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, "", fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master := os.NewFile(uintptr(masterFD), "/dev/ptmx")

	var unlock int32
	if err := ioctlPtr(master.Fd(), linuxTIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		_ = master.Close()
		return nil, nil, "", fmt.Errorf("TIOCSPTLCK: %w", err)
	}

	var ptyNum uint32
	if err := ioctlPtr(master.Fd(), linuxTIOCGPTN, unsafe.Pointer(&ptyNum)); err != nil {
		_ = master.Close()
		return nil, nil, "", fmt.Errorf("TIOCGPTN: %w", err)
	}

	slaveName := fmt.Sprintf("/dev/pts/%d", ptyNum)
	slaveFD, err := syscall.Open(slaveName, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, "", fmt.Errorf("open slave %s: %w", slaveName, err)
	}
	return master, os.NewFile(uintptr(slaveFD), slaveName), slaveName, nil
}

func setWinsize(fd uintptr, ws Winsize) error {
	return ioctlPtr(fd, linuxTIOCSWINSZ, unsafe.Pointer(&ws))
}

func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}
