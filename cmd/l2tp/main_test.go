package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigReadSizeAndPermissions(t *testing.T) {
	for _, mode := range []os.FileMode{0600, 0640, 0644} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{}`), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		var warnings bytes.Buffer
		data, err := readConfig(path, &warnings)
		if err != nil || string(data) != `{}` {
			t.Fatal(err)
		}
		if (warnings.Len() > 0) != (mode&0077 != 0) {
			t.Fatalf("wrong permission warning for %o", mode)
		}
	}
	path := filepath.Join(t.TempDir(), "large.json")
	if err := os.WriteFile(path, make([]byte, maxConfigBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfig(path, io.Discard); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal("oversize config accepted")
	}
	if _, err := readConfig(t.TempDir(), io.Discard); err == nil {
		t.Fatal("directory accepted")
	}
}

func TestServeHelpAndUsage(t *testing.T) {
	for _, args := range [][]string{
		{"-h"},
		{"--help"},
	} {
		var output bytes.Buffer
		if code := run(args, &output, &output); code != 0 || !strings.Contains(output.String(), "l2tp -config FILE") {
			t.Fatalf("help for %q: exit %d, output %q", args, code, output.String())
		}
	}
	for _, args := range [][]string{
		nil,
		{"-config"},
		{"-config="},
		{"-config", "unused.json", "extra"},
		{"-setup-nat"},
	} {
		if code := run(args, io.Discard, io.Discard); code == 0 {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestRejectLegacyStartup(t *testing.T) {
	for _, args := range [][]string{
		{"serve", "l2tp", "-config", "config.json"},
		{"serve", "l2tp", "-h"},
	} {
		var output bytes.Buffer
		if code := run(args, io.Discard, &output); code != 2 || !strings.Contains(output.String(), `unknown command "serve"`) {
			t.Fatalf("legacy args %q: exit %d, output %q", args, code, output.String())
		}
	}
}

func TestServeRejectsMissingAndUnrelatedInbounds(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{`{}`, "configuration must contain an L2TP inbound"},
		{`{"inbounds":[{"type":"tun","tag":"tun"}]}`, "tun"},
		{`{"experimental":{"clash_api":{}}}`, "configuration must contain an L2TP inbound"},
		{`{"inbounds":[{"type":"l2tp","tag":"vpn","public_ip":"127.0.0.1","psk":"test-only"}],"experimental":{"clash_api":{}}}`, "management APIs and debug server are not included"},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(tc.config), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"-config", path},
			{"-config=" + path},
		} {
			var output bytes.Buffer
			if code := run(args, io.Discard, &output); code != 1 || !strings.Contains(output.String(), tc.want) {
				t.Fatalf("args %q: want error %q; exit %d, output %q", args, tc.want, code, output.String())
			}
		}
	}
}
