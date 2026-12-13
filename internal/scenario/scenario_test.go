package scenario

import (
	"fmt"
	"io"
	"strings"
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

// TestDeterministic checks that a seed always gives the same run: a failure
// found with a seed can be replayed exactly (step 9). Step 0 runs real
// threads and is left out.
func TestDeterministic(t *testing.T) {
	for _, st := range Steps() {
		if st.N == 0 {
			continue
		}
		var a, b strings.Builder
		st.Run(&a, 1)
		st.Run(&b, 1)
		if a.String() != b.String() {
			t.Errorf("step %d: two runs with seed 1 differ", st.N)
		}
	}
}
