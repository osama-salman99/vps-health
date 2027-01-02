package metrics

import (
	"syscall"
	"testing"
)

// Space held back for root is not free to the apps, so it must not be shown as free.
func TestSpaceLeavesOutWhatIsHeldForRoot(t *testing.T) {
	used, free := space(syscall.Statfs_t{Bsize: 4096, Blocks: 1000, Bfree: 130, Bavail: 80})
	if used != 870*4096 {
		t.Errorf("used = %d, want %d", used, 870*4096)
	}
	if free != 80*4096 {
		t.Errorf("free = %d, want %d: the blocks held for root were counted", free, 80*4096)
	}
}
