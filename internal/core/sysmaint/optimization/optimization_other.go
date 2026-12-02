//go:build !darwin && !windows

package optimization

import "context"

func Scan(context.Context) ([]Item, error) {
	out := make([]Item, len(Definitions))
	copy(out, Definitions)
	for i := range out {
		out[i].Available = false
	}
	return out, nil
}

func Apply(context.Context, string, Target) error { return ErrUnsupported{} }

type ErrUnsupported struct{}

func (ErrUnsupported) Error() string { return "system optimization is unavailable on this platform" }
