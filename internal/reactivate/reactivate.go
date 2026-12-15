// Package reactivate deactivates and re-activates a plugin after a setup
// change, rolling back to the previous setup once if activation fails.
package reactivate

import "fmt"

// Result reports how Run finished.
type Result int

const (
	// Activated means the plugin is active with the new settings.
	Activated Result = iota
	// RolledBack means the new activation failed and the old setup is active.
	RolledBack
	// Failed means both activation attempts failed and the plugin is inactive.
	Failed
)

// Plan describes one deactivate/re-activate cycle. SetSettings rolls both the
// sample rate and block size so a failed activation can restore the previous
// setup exactly once.
type Plan struct {
	Format      string
	OldRate     float64
	OldBlock    int
	NewRate     float64
	NewBlock    int
	Deactivate  func()
	SetSettings func(rate float64, block int)
	Activate    func() error
	Fail        func(error)
	Logf        func(format string, args ...any)
}

// Run deactivates and re-activates a plugin after a setup change. A failed
// activation with changed settings rolls back to the previous setup once; if
// that also fails Fail receives a sticky error and the plugin stays inactive.
func Run(p Plan) Result {
	if p.Deactivate != nil {
		p.Deactivate()
	}
	if err := p.Activate(); err != nil {
		reactivateErr := fmt.Errorf("cannot reactivate the %s plugin at %g Hz: %w", p.Format, p.NewRate, err)
		changed := p.OldRate > 0 && p.OldBlock > 0 &&
			(p.OldRate != p.NewRate || p.OldBlock != p.NewBlock)
		if changed {
			p.SetSettings(p.OldRate, p.OldBlock)
			if retryErr := p.Activate(); retryErr != nil {
				p.SetSettings(p.NewRate, p.NewBlock)
				if p.Fail != nil {
					p.Fail(fmt.Errorf("%v; cannot restore %v Hz / %d frames: %w",
						reactivateErr, p.OldRate, p.OldBlock, retryErr))
				}
				return Failed
			}
			if p.Logf != nil {
				p.Logf("%v; continuing with %v Hz / %d frames",
					reactivateErr, p.OldRate, p.OldBlock)
			}
			return RolledBack
		}
		if p.Fail != nil {
			p.Fail(reactivateErr)
		}
		return Failed
	}
	return Activated
}
