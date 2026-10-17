package deployer

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalArtifactOnlyUsesACopyMatchingTheReleaseChecksum(t *testing.T) {
	root := t.TempDir()
	libs := filepath.Join(root, "runner-2", "_work", "cart", "cart", "build", "libs")
	if err := os.MkdirAll(libs, 0o755); err != nil {
		t.Fatal(err)
	}
	old := localArtifactDirs
	localArtifactDirs = func(repo string) []string { return []string{filepath.Join(root, "runner*", "_work", repo, repo, "build", "libs")} }
	defer func() { localArtifactDirs = old }()

	jar := []byte("the jar the release published")
	sum := sha256.Sum256(jar)
	want := hex.EncodeToString(sum[:])
	out := t.TempDir()

	// Not built here: download instead.
	if got := localArtifact("cart", "cart-1.0.0.jar", want, out); got != "" {
		t.Fatalf("nothing on disk, yet a local copy was used: %s", got)
	}

	// A different build of the same name (an older run, a tampered file): refused.
	os.WriteFile(filepath.Join(libs, "cart-1.0.0.jar"), []byte("some other build"), 0o644)
	if got := localArtifact("cart", "cart-1.0.0.jar", want, out); got != "" {
		t.Fatalf("a file that does not match the release checksum was used: %s", got)
	}

	// No published checksum: nothing local is trusted.
	if got := localArtifact("cart", "cart-1.0.0.jar", "", out); got != "" {
		t.Fatalf("used a local copy without a checksum to check it against: %s", got)
	}

	// A link in place of the jar: refused even if what it points at matches.
	target := filepath.Join(root, "elsewhere.jar")
	os.WriteFile(target, jar, 0o644)
	os.Remove(filepath.Join(libs, "cart-1.0.0.jar"))
	os.Symlink(target, filepath.Join(libs, "cart-1.0.0.jar"))
	if got := localArtifact("cart", "cart-1.0.0.jar", want, out); got != "" {
		t.Fatalf("followed a link to another file: %s", got)
	}

	// The real build: used, as a copy in the download folder.
	os.Remove(filepath.Join(libs, "cart-1.0.0.jar"))
	os.WriteFile(filepath.Join(libs, "cart-1.0.0.jar"), jar, 0o644)
	got := localArtifact("cart", "cart-1.0.0.jar", want, out)
	if got == "" || filepath.Dir(got) != out {
		t.Fatalf("the matching local build was not used (got %q)", got)
	}
	if b, _ := os.ReadFile(got); string(b) != string(jar) {
		t.Fatalf("the copy differs from the build")
	}
	if left, _ := filepath.Glob(filepath.Join(out, "deploy-*")); len(left) != 1 {
		t.Fatalf("rejected copies were left behind: %v", left)
	}
}
