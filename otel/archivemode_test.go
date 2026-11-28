package otel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The archive holds the full text of every Claude prompt: no other account on the VPS may
// read it, whether the file is new, was left world-readable by an older release, or was
// just rewritten by a roll.
func TestPromptArchiveIsReadableOnlyByItsOwner(t *testing.T) {
	dir := t.TempDir()
	prev := archiveFile
	archiveFile = filepath.Join(dir, "claude-telemetry.jsonl")
	t.Cleanup(func() { archiveFile = prev })

	mode := func() os.FileMode {
		fi, err := os.Stat(archiveFile)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}

	s := newStore()
	s.open()
	s.file.Close()
	if m := mode(); m != 0o600 {
		t.Fatalf("new archive has mode %o, want 600", m)
	}

	os.Chmod(archiveFile, 0o644) // as an older release left it
	s.open()
	s.file.Close()
	if m := mode(); m != 0o600 {
		t.Fatalf("existing archive kept mode %o, want 600", m)
	}

	os.WriteFile(archiveFile, []byte(strings.Repeat("x\n", archiveMaxBytes/2+1)), 0o644)
	rollArchive(archiveFile)
	if m := mode(); m != 0o600 {
		t.Fatalf("rolled archive has mode %o, want 600", m)
	}
}
