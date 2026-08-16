package main

import "testing"

// TestProbeRemoveArrayElementRemoved asserts that removing an array element
// at a valid index actually drops that element (RFC 6902 remove on an array
// index shrinks the array by one at that position).
func TestProbeRemoveArrayElementRemoved(t *testing.T) {
	out, err := Apply(parseJSON(`[10,20,30]`), opsFromJSON(`[{"op":"remove","path":"/1"}]`))
	if err != nil {
		t.Fatalf("remove /1: unexpected error %v", err)
	}
	if got := mustJSON(out); got != `[10,30]` {
		t.Fatalf("remove /1: got %s want [10,30]", got)
	}
}
