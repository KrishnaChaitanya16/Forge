package controller

import "context"

// AdmitAll is a placeholder capacity.Admitter that admits everything. It exists
// only until the capacity worker is implemented; it enforces no limit.
type AdmitAll struct{}

// Admit always admits.
func (AdmitAll) Admit(context.Context, string, string) error { return nil }

// HasFreeSlot always reports room.
func (AdmitAll) HasFreeSlot(context.Context) (bool, error) { return true, nil }

// Release is a no-op.
func (AdmitAll) Release(string) {}
