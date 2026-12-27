package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReadConfigRejectsFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readConfig(path, io.Discard)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "config must be a regular file") {
			t.Fatalf("readConfig returned %v for a FIFO", err)
		}
	case <-time.After(2 * time.Second):
		// Open both ends on Linux to release a reader blocked in open.
		pipe, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		if err == nil {
			defer pipe.Close()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
		t.Fatal("readConfig blocked opening a FIFO without a writer")
	}
}

func TestReadConfigAcceptsSymlinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "versioned.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.json")
	if err := os.Symlink(filepath.Base(file), link); err != nil {
		t.Fatal(err)
	}
	data, err := readConfig(link, io.Discard)
	if err != nil || string(data) != "{}" {
		t.Fatalf("readConfig returned %q, %v for a symlink to a regular file", data, err)
	}
}
