package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// operation holds the raw JSON of each field of a single patch operation.
// json.RawMessage is used so that "field absent" can be distinguished from
// "field present but null / empty-string" -- this matters for `value` (which
// may legitimately be null) and for `path` / `from` (which may legitimately be
// "", the root pointer).
type operation struct {
	Op    json.RawMessage `json:"op"`
	Path  json.RawMessage `json:"path"`
	From  json.RawMessage `json:"from"`
	Value json.RawMessage `json:"value"`
}

// patchError carries the index of the first failing operation and a reason.
type patchError struct {
	Index  int
	Reason string
}

func (e *patchError) Error() string {
	return fmt.Sprintf("operation %d failed: %s", e.Index, e.Reason)
}

// Sentinel errors for patch application. Their .Error() strings are surfaced
// verbatim as the failure "reason" in 422 responses.
var (
	errPathNotFound     = errors.New("path not found")
	errInvalidPointer   = errors.New("invalid pointer")
	errIndexOutOfRange  = errors.New("array index out of range")
	errNotContainer     = errors.New("path target is not a container")
	errCannotRemoveRoot = errors.New("cannot remove root")
	errUnknownOp        = errors.New("unknown operation")
	errTestFailed       = errors.New("test failed")
	errMoveConflict     = errors.New("cannot move into own descendant")
)

func errMissing(field string) error { return fmt.Errorf("missing required field: %s", field) }
func errInvalid(field string) error { return fmt.Errorf("invalid %s", field) }

// Apply applies the operations to a deep copy of doc and returns the result.
// On any failure it returns the original doc unchanged together with a
// *patchError describing the first failing operation; the original doc is
// never partially mutated, so a caller that keeps the original on error
// observes a fully atomic commit/rollback.
func Apply(doc interface{}, rawOps []json.RawMessage) (interface{}, error) {
	work := deepCopy(doc)
	for i, raw := range rawOps {
		var op operation
		if err := json.Unmarshal(raw, &op); err != nil {
			return doc, &patchError{Index: i, Reason: "invalid operation"}
		}
		newWork, err := applyOp(work, op)
		if err != nil {
			return doc, &patchError{Index: i, Reason: err.Error()}
		}
		work = newWork
	}
	return work, nil
}

func applyOp(doc interface{}, op operation) (interface{}, error) {
	name, err := op.opName()
	if err != nil {
		return nil, err
	}
	path, err := op.pathStr()
	if err != nil {
		return nil, err
	}
	switch name {
	case "add":
		val, ok, err := op.valueOf()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errMissing("value")
		}
		segs, err := parsePointer(path)
		if err != nil {
			return nil, err
		}
		return opAdd(doc, segs, val)
	case "replace":
		val, ok, err := op.valueOf()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errMissing("value")
		}
		segs, err := parsePointer(path)
		if err != nil {
			return nil, err
		}
		return opReplace(doc, segs, val)
	case "remove":
		segs, err := parsePointer(path)
		if err != nil {
			return nil, err
		}
		return opRemove(doc, segs)
	case "move":
		from, ok, err := op.fromStr()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errMissing("from")
		}
		fromSegs, err := parsePointer(from)
		if err != nil {
			return nil, err
		}
		pathSegs, err := parsePointer(path)
		if err != nil {
			return nil, err
		}
		return opMove(doc, fromSegs, pathSegs)
	case "copy":
		from, ok, err := op.fromStr()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errMissing("from")
		}
		fromSegs, err := parsePointer(from)
		if err != nil {
			return nil, err
		}
		pathSegs, err := parsePointer(path)
		if err != nil {
			return nil, err
		}
		return opCopy(doc, fromSegs, pathSegs)
	case "test":
		val, ok, err := op.valueOf()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errMissing("value")
		}
		segs, err := parsePointer(path)
		if err != nil {
			return nil, err
		}
		return opTest(doc, segs, val)
	default:
		return nil, errUnknownOp
	}
}

// field accessors -----------------------------------------------------------

func (o operation) opName() (string, error) {
	if len(o.Op) == 0 {
		return "", errMissing("op")
	}
	var s string
	if err := json.Unmarshal(o.Op, &s); err != nil {
		return "", errInvalid("op")
	}
	return s, nil
}

func (o operation) pathStr() (string, error) {
	if len(o.Path) == 0 {
		return "", errMissing("path")
	}
	var s string
	if err := json.Unmarshal(o.Path, &s); err != nil {
		return "", errInvalid("path")
	}
	return s, nil
}

func (o operation) fromStr() (string, bool, error) {
	if len(o.From) == 0 {
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(o.From, &s); err != nil {
		return "", false, errInvalid("from")
	}
	return s, true, nil
}

func (o operation) valueOf() (interface{}, bool, error) {
	if len(o.Value) == 0 {
		return nil, false, nil
	}
	var v interface{}
	if err := json.Unmarshal(o.Value, &v); err != nil {
		return nil, false, errInvalid("value")
	}
	return v, true, nil
}

// JSON Pointer (RFC 6901) ---------------------------------------------------

// parsePointer splits a JSON Pointer into decoded reference tokens.
// "" -> []; "/a/b" -> ["a","b"]. Tokens decode ~1 -> "/" then ~0 -> "~"
// (order mandated by RFC 6901).
func parsePointer(p string) ([]string, error) {
	if p == "" {
		return nil, nil
	}
	if !strings.HasPrefix(p, "/") {
		return nil, errInvalidPointer
	}
	parts := strings.Split(p[1:], "/")
	for i, s := range parts {
		parts[i] = decodeToken(s)
	}
	return parts, nil
}

func decodeToken(s string) string {
	if !strings.Contains(s, "~") {
		return s
	}
	s = strings.ReplaceAll(s, "~1", "/")
	s = strings.ReplaceAll(s, "~0", "~")
	return s
}

// arrayIndex parses an array reference token. When allowAppend is true, "-"
// and an index equal to the slice length are accepted (append); otherwise the
// index must name an existing position in [0, length).
func arrayIndex(seg string, length int, allowAppend bool) (int, error) {
	if seg == "-" {
		if allowAppend {
			return length, nil
		}
		return 0, errIndexOutOfRange
	}
	idx, err := strconv.Atoi(seg)
	if err != nil || idx < 0 {
		return 0, errIndexOutOfRange
	}
	if allowAppend {
		if idx > length {
			return 0, errIndexOutOfRange
		}
		return idx, nil
	}
	if idx >= length {
		return 0, errIndexOutOfRange
	}
	return idx, nil
}

// deepCopy returns a fully independent copy of a decoded JSON value. Primitives
// are immutable and returned as-is; maps and slices are copied recursively.
func deepCopy(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		m := make(map[string]interface{}, len(x))
		for k, val := range x {
			m[k] = deepCopy(val)
		}
		return m
	case []interface{}:
		s := make([]interface{}, len(x))
		for i, val := range x {
			s[i] = deepCopy(val)
		}
		return s
	default:
		return v
	}
}

// get retrieves the value at segs within doc.
func get(doc interface{}, segs []string) (interface{}, error) {
	cur := doc
	for _, seg := range segs {
		next, err := descend(cur, seg)
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// descend returns the child of cur named by seg. cur must be a container.
func descend(cur interface{}, seg string) (interface{}, error) {
	switch c := cur.(type) {
	case map[string]interface{}:
		v, ok := c[seg]
		if !ok {
			return nil, errPathNotFound
		}
		return v, nil
	case []interface{}:
		idx, err := arrayIndex(seg, len(c), false)
		if err != nil {
			return nil, err
		}
		return c[idx], nil
	default:
		return nil, errNotContainer
	}
}

// isProperDescendant reports whether fromSegs is a proper prefix of pathSegs,
// i.e. path lies strictly inside from (moving a value into its own descendant).
// path == from (same tokens) is NOT a conflict: it is a legal no-op move.
func isProperDescendant(pathSegs, fromSegs []string) bool {
	if len(fromSegs) >= len(pathSegs) {
		return false
	}
	for i := range fromSegs {
		if pathSegs[i] != fromSegs[i] {
			return false
		}
	}
	return true
}

// operations ---------------------------------------------------------------

func opAdd(doc interface{}, segs []string, value interface{}) (interface{}, error) {
	if len(segs) == 0 {
		return value, nil
	}
	seg, rest := segs[0], segs[1:]
	switch d := doc.(type) {
	case map[string]interface{}:
		if len(rest) == 0 {
			d[seg] = value // create or overwrite the key
			return d, nil
		}
		child, ok := d[seg]
		if !ok {
			return nil, errPathNotFound
		}
		newChild, err := opAdd(child, rest, value)
		if err != nil {
			return nil, err
		}
		d[seg] = newChild
		return d, nil
	case []interface{}:
		idx, err := arrayIndex(seg, len(d), len(rest) == 0)
		if err != nil {
			return nil, err
		}
		if len(rest) == 0 {
			out := make([]interface{}, 0, len(d)+1)
			out = append(out, d[:idx]...)
			out = append(out, value)
			out = append(out, d[idx:]...)
			return out, nil
		}
		newChild, err := opAdd(d[idx], rest, value)
		if err != nil {
			return nil, err
		}
		d[idx] = newChild
		return d, nil
	default:
		return nil, errNotContainer
	}
}

func opReplace(doc interface{}, segs []string, value interface{}) (interface{}, error) {
	if len(segs) == 0 {
		return value, nil
	}
	seg, rest := segs[0], segs[1:]
	switch d := doc.(type) {
	case map[string]interface{}:
		child, ok := d[seg]
		if !ok {
			return nil, errPathNotFound
		}
		if len(rest) == 0 {
			d[seg] = value
			return d, nil
		}
		newChild, err := opReplace(child, rest, value)
		if err != nil {
			return nil, err
		}
		d[seg] = newChild
		return d, nil
	case []interface{}:
		idx, err := arrayIndex(seg, len(d), false)
		if err != nil {
			return nil, err
		}
		if len(rest) == 0 {
			d[idx] = value
			return d, nil
		}
		newChild, err := opReplace(d[idx], rest, value)
		if err != nil {
			return nil, err
		}
		d[idx] = newChild
		return d, nil
	default:
		return nil, errNotContainer
	}
}

func opRemove(doc interface{}, segs []string) (interface{}, error) {
	if len(segs) == 0 {
		return nil, errCannotRemoveRoot
	}
	seg, rest := segs[0], segs[1:]
	switch d := doc.(type) {
	case map[string]interface{}:
		child, ok := d[seg]
		if !ok {
			return nil, errPathNotFound
		}
		if len(rest) == 0 {
			delete(d, seg)
			return d, nil
		}
		newChild, err := opRemove(child, rest)
		if err != nil {
			return nil, err
		}
		d[seg] = newChild
		return d, nil
	case []interface{}:
		idx, err := arrayIndex(seg, len(d), false)
		if err != nil {
			return nil, err
		}
		if len(rest) == 0 {
			out := make([]interface{}, 0, len(d)-1)
			out = append(out, d[:idx]...)
			out = append(out, d[idx:]...)
			return out, nil
		}
		newChild, err := opRemove(d[idx], rest)
		if err != nil {
			return nil, err
		}
		d[idx] = newChild
		return d, nil
	default:
		return nil, errNotContainer
	}
}

// opMove is functionally a remove at `from` followed by an add at `path` with
// the removed value. The path is resolved against the post-removal document.
// Moving a value into its own descendant is rejected before any mutation.
func opMove(doc interface{}, fromSegs, pathSegs []string) (interface{}, error) {
	if isProperDescendant(pathSegs, fromSegs) {
		return nil, errMoveConflict
	}
	val, err := get(doc, fromSegs)
	if err != nil {
		return nil, err
	}
	valCopy := deepCopy(val)
	doc, err = opRemove(doc, fromSegs)
	if err != nil {
		return nil, err
	}
	doc, err = opAdd(doc, pathSegs, valCopy)
	if err != nil {
		return nil, err
	}
	return doc, nil
}

// opCopy deep-copies the value at `from` and adds it at `path`, leaving the
// original in place. No descendant check applies.
func opCopy(doc interface{}, fromSegs, pathSegs []string) (interface{}, error) {
	val, err := get(doc, fromSegs)
	if err != nil {
		return nil, err
	}
	return opAdd(doc, pathSegs, deepCopy(val))
}

func opTest(doc interface{}, segs []string, value interface{}) (interface{}, error) {
	actual, err := get(doc, segs)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(actual, value) {
		return nil, errTestFailed
	}
	return doc, nil
}
