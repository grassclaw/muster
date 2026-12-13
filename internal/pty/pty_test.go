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
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPTYLifecycleAndResize(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "stty size; read line; stty size; echo \"GOT:$line\"")
	p, err := Start(cmd, 30, 100)
	if err != nil {
		t.Fatalf("Start PTY: %v", err)
	}
	defer func() { _ = p.Close() }()

	if p.SlaveName() == "" {
		t.Fatal("expected non-empty slave PTY path")
	}

	outCh := make(chan string, 16)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		tmp := make([]byte, 512)
		for {
			n, rerr := p.Read(tmp)
			if n > 0 {
				outCh <- string(tmp[:n])
			}
			if rerr != nil {
				return
			}
		}
	}()

	var buf strings.Builder
	deadline := time.After(3 * time.Second)
	for !strings.Contains(buf.String(), "30 100") {
		select {
		case chunk := <-outCh:
			buf.WriteString(chunk)
		case <-deadline:
			t.Fatalf("timed out waiting for initial stty size '30 100', got %q", buf.String())
		}
	}

	if err := p.SetSize(42, 120); err != nil {
		t.Fatalf("SetSize: %v", err)
	}

	if _, err := p.Write([]byte("hello-pty\r")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	if err := cmd.Wait(); err != nil {
		t.Fatalf("cmd.Wait: %v", err)
	}

	for {
		select {
		case chunk := <-outCh:
			buf.WriteString(chunk)
		case <-doneCh:
			goto drainDone
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for PTY EOF after child exit")
		}
	}

drainDone:
	for {
		select {
		case chunk := <-outCh:
			buf.WriteString(chunk)
		default:
			goto verify
		}
	}

verify:
	out := buf.String()
	if !strings.Contains(out, "30 100") {
		t.Fatalf("expected initial stty size '30 100', got %q", out)
	}
	if !strings.Contains(out, "42 120") {
		t.Fatalf("expected resized stty size '42 120', got %q", out)
	}
	if !strings.Contains(out, "GOT:hello-pty") {
		t.Fatalf("expected echoed 'GOT:hello-pty', got %q", out)
	}
}

func TestKillGroupTerminatesChild(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "sleep 30")
	p, err := Start(cmd, 24, 80)
	if err != nil {
		t.Fatalf("Start PTY: %v", err)
	}
	defer func() { _ = p.Close() }()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	if err := KillGroup(cmd.Process.Pid); err != nil {
		t.Fatalf("KillGroup: %v", err)
	}

	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for killed process group to exit")
	}

	buf := make([]byte, 64)
	_, rerr := p.Read(buf)
	if rerr != nil && rerr != io.EOF {
		// Drain remaining data if any; next read must hit EOF.
		_, rerr = p.Read(buf)
		if rerr != nil && rerr != io.EOF {
			t.Fatalf("expected EOF after kill, got %v", rerr)
		}
	}
}
