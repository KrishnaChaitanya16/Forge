// Package capacity holds admission and restoration limits.
package capacity

import "context"

// Admitter lives in the OPERATOR only. Implementations must serialise decisions
// through one goroutine so two concurrent admissions cannot both observe "9 active"
// and both be admitted.
type Admitter interface {
	// Admit blocks until a slot is available or ctx expires.
	Admit(ctx context.Context, envName, priority string) error
	// HasFreeSlot is advisory and reserves nothing; used by predictive wake.
	HasFreeSlot(ctx context.Context) (bool, error)
	// Release frees a slot. Called on every transition OUT of ACTIVE.
	Release(envName string)
}
