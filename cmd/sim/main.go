// Command sim runs the demonstration of each step in the simulator.
//
//	go run ./cmd/sim            # all steps
//	go run ./cmd/sim -step 3    # one step
//	go run ./cmd/sim -seed 42   # another random seed (same seed = same run)
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/xiaobaowan1988/distributed-system/internal/scenario"
)

func main() {
	step := flag.Int("step", -1, "step to run (-1 = all)")
	seed := flag.Int64("seed", 1, "random seed")
	list := flag.Bool("list", false, "list the steps")
	flag.Parse()
	if *list {
		for _, s := range scenario.Steps() {
			fmt.Printf("%2d  %s\n", s.N, s.Title)
		}
		return
	}
	ran := false
	for _, s := range scenario.Steps() {
		if *step >= 0 && s.N != *step {
			continue
		}
		ran = true
		if err := s.Run(os.Stdout, *seed); err != nil {
			fmt.Fprintf(os.Stderr, "step %d: %v\n", s.N, err)
			os.Exit(1)
		}
	}
	if !ran {
		fmt.Fprintf(os.Stderr, "no step %d (see -list)\n", *step)
		os.Exit(2)
	}
}
