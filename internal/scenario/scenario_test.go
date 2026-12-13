package scenario

import (
	"fmt"
	"io"
	"testing"
)

// TestSteps runs every demonstration with several seeds: each one returns
// an error when its fix does not hold.
func TestSteps(t *testing.T) {
	seeds := 20
	if testing.Short() {
		seeds = 3
	}
	for _, st := range Steps() {
		t.Run(fmt.Sprintf("step%d", st.N), func(t *testing.T) {
			for seed := int64(1); seed <= int64(seeds); seed++ {
				if err := st.Run(io.Discard, seed); err != nil {
					t.Fatalf("seed %d: %v", seed, err)
				}
			}
		})
	}
}
