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

// Package pty allocates POSIX pseudo-terminals, manages raw terminal state,
// and supervises child process groups without external dependencies.
package pty

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Winsize represents terminal dimensions in character cells and pixels.
type Winsize struct {
	Rows   uint16
	Cols   uint16
	Xpixel uint16
	Ypixel uint16
}

// PTY wraps the master side of an allocated pseudo-terminal.
type PTY struct {
	master    *os.File
	slaveName string
	mu        sync.Mutex
	closed    bool
}

// Start opens a PTY pair, binds the slave side to cmd's stdio with a new
// controlling session, starts cmd, and immediately closes the parent's slave fd.
func Start(cmd *exec.Cmd, rows, cols uint16) (*PTY, error) {
	if rows == 0 {
		rows = 24
	}
	if cols == 0 {
		cols = 80
	}

	master, slave, slaveName, err := openPair()
	if err != nil {
		return nil, err
	}

	if err := setWinsize(master.Fd(), Winsize{Rows: rows, Cols: cols}); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, err
	}

	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setctty = true
	cmd.SysProcAttr.Ctty = 0

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, err
	}

	// Close slave in parent immediately so master Read returns EOF/EIO on child exit.
	_ = slave.Close()

	return &PTY{
		master:    master,
		slaveName: slaveName,
	}, nil
}

// SlaveName returns the device path of the slave PTY.
func (p *PTY) SlaveName() string {
	return p.slaveName
}

// Read reads output bytes from the PTY master. EIO after child exit is normalized to io.EOF.
func (p *PTY) Read(b []byte) (int, error) {
	n, err := p.master.Read(b)
	if err != nil && isPTYEOF(err) {
		if n > 0 {
			return n, nil
		}
		return 0, io.EOF
	}
	return n, err
}

// Write writes input bytes to the PTY master.
func (p *PTY) Write(b []byte) (int, error) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return 0, os.ErrClosed
	}
	return p.master.Write(b)
}

// SetSize updates the PTY window dimensions and delivers SIGWINCH to the foreground group.
func (p *PTY) SetSize(rows, cols uint16) error {
	if rows == 0 || cols == 0 {
		return nil
	}
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return os.ErrClosed
	}
	return setWinsize(p.master.Fd(), Winsize{Rows: rows, Cols: cols})
}

// Close closes the PTY master fd.
func (p *PTY) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.mu.Unlock()
	return p.master.Close()
}

// KillGroup sends SIGTERM to the child's process group, waits briefly for exit,
// and escalates to SIGKILL if any process in the group remains alive.
func KillGroup(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		err := syscall.Kill(-pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}

	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

func isPTYEOF(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO)
}
