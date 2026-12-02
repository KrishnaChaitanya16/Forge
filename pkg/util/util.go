// Package util holds small helpers shared by Forge components.
package util

import "time"

// ParseDuration wraps time.ParseDuration and returns 0 on error. Every duration
// field is pattern-validated by the CRD, so a failure means validation was
// bypassed; returning 0 lets callers skip the policy instead of panicking.
func ParseDuration(s string) time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return d
}

// BoolPtr returns a pointer to b.
func BoolPtr(b bool) *bool { return &b }
