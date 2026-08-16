package main

import "testing"

func TestApply_ReplaceAndAppend(t *testing.T) {
	doc := parseJSON(`{"a":{"b":[1,2,3]},"c":"x"}`)
	out, err := Apply(doc, opsFromJSON(`[{"op":"replace","path":"/c","value":"y"},{"op":"add","path":"/a/b/-","value":4}]`))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"a":{"b":[1,2,3,4]},"c":"y"}`
	if got := mustJSON(out); got != want {
		t.Errorf("got %s want %s", got, want)
	}
	if got := mustJSON(doc); got != `{"a":{"b":[1,2,3]},"c":"x"}` {
		t.Errorf("original mutated: %s", got)
	}
}

func TestApply_TestPassThenRemove(t *testing.T) {
	out, err := Apply(parseJSON(`{"a":{"b":[1,2,3,4]},"c":"y"}`), opsFromJSON(`[{"op":"test","path":"/a/b/0","value":1},{"op":"remove","path":"/a/b/1"}]`))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"a":{"b":[1,3,4]},"c":"y"}`
	if got := mustJSON(out); got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestApply_TestFailureRollback(t *testing.T) {
	doc := parseJSON(`{"c":"y","a":[1]}`)
	out, err := Apply(doc, opsFromJSON(`[{"op":"test","path":"/c","value":"WRONG"},{"op":"remove","path":"/a"}]`))
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	pe, ok := err.(*patchError)
	if !ok {
		t.Fatalf("expected *patchError, got %T", err)
	}
	if pe.Index != 0 {
		t.Errorf("index: got %d want 0", pe.Index)
	}
	if pe.Reason != "test failed" {
		t.Errorf("reason: got %q want %q", pe.Reason, "test failed")
	}
	if got := mustJSON(out); got != `{"a":[1],"c":"y"}` {
		t.Errorf("original mutated on rollback: %s", got)
	}
}

func TestApply_PathNotFoundRollback(t *testing.T) {
	doc := parseJSON(`{"x":1}`)
	out, err := Apply(doc, opsFromJSON(`[{"op":"replace","path":"/nope","value":1}]`))
	if err == nil {
		t.Fatal("expected error")
	}
	pe := err.(*patchError)
	if pe.Index != 0 {
		t.Errorf("index: got %d want 0", pe.Index)
	}
	if got := mustJSON(out); got != `{"x":1}` {
		t.Errorf("original mutated: %s", got)
	}
}

func TestApply_ArrayIndexBounds(t *testing.T) {
	if _, err := Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"add","path":"/5","value":30}]`)); err == nil {
		t.Error("expected out-of-range error for add at /5")
	}
	out, err := Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"add","path":"/2","value":30}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `[10,20,30]` {
		t.Errorf("append at len: got %s", got)
	}
	out, err = Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"add","path":"/-","value":40}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `[10,20,40]` {
		t.Errorf("append via -: got %s", got)
	}
	if _, err := Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"replace","path":"/2","value":30}]`)); err == nil {
		t.Error("expected out-of-range error for replace at /2")
	}
	if _, err := Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"remove","path":"/5"}]`)); err == nil {
		t.Error("expected out-of-range error for remove at /5")
	}
}

func TestApply_MoveConflict(t *testing.T) {
	doc := parseJSON(`{"a":{"x":1}}`)
	out, err := Apply(doc, opsFromJSON(`[{"op":"move","from":"/a","path":"/a/y"}]`))
	if err == nil {
		t.Fatal("expected move conflict error")
	}
	pe := err.(*patchError)
	if pe.Index != 0 {
		t.Errorf("index: got %d want 0", pe.Index)
	}
	if pe.Reason != "cannot move into own descendant" {
		t.Errorf("reason: got %q", pe.Reason)
	}
	if got := mustJSON(out); got != `{"a":{"x":1}}` {
		t.Errorf("original mutated: %s", got)
	}
}

func TestApply_RootOperations(t *testing.T) {
	out, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"add","path":"","value":[1,2,3]}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `[1,2,3]` {
		t.Errorf("root add: got %s", got)
	}
	if _, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"remove","path":""}]`)); err == nil {
		t.Error("expected cannot-remove-root error")
	}
	out, err = Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"replace","path":"","value":"hello"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `"hello"` {
		t.Errorf("scalar root replace: got %s", got)
	}
}

func TestApply_PointerEscapes(t *testing.T) {
	out, err := Apply(parseJSON(`{"a/b":1,"c~d":2}`), opsFromJSON(`[{"op":"replace","path":"/a~1b","value":9},{"op":"replace","path":"/c~0d","value":8}]`))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"a/b":9,"c~d":8}`
	if got := mustJSON(out); got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestApply_MoveAndCopy(t *testing.T) {
	out, err := Apply(parseJSON(`{"a":1,"b":2}`), opsFromJSON(`[{"op":"move","from":"/a","path":"/c"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `{"b":2,"c":1}` {
		t.Errorf("move: got %s", got)
	}
	out, err = Apply(parseJSON(`{"a":[1,2]}`), opsFromJSON(`[{"op":"copy","from":"/a","path":"/b"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `{"a":[1,2],"b":[1,2]}` {
		t.Errorf("copy: got %s", got)
	}
	out2, err := Apply(out, opsFromJSON(`[{"op":"add","path":"/b/-","value":99}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out2); got != `{"a":[1,2],"b":[1,2,99]}` {
		t.Errorf("copy not deep: got %s", got)
	}
}

func TestApply_BooleanStaysBool(t *testing.T) {
	out, err := Apply(parseJSON(`{"flag":false}`), opsFromJSON(`[{"op":"replace","path":"/flag","value":true}]`))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := out.(map[string]interface{})
	if !ok {
		t.Fatalf("result not an object: %T", out)
	}
	flag, isBool := m["flag"].(bool)
	if !isBool || !flag {
		t.Errorf("flag should be bool true, got %T=%v", m["flag"], m["flag"])
	}
}

func TestApply_UnknownOp(t *testing.T) {
	_, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"frobnicate","path":"/x"}]`))
	if err == nil {
		t.Fatal("expected unknown op error")
	}
	pe := err.(*patchError)
	if pe.Reason != "unknown operation" {
		t.Errorf("reason: got %q", pe.Reason)
	}
}

func TestApply_MissingValue(t *testing.T) {
	_, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"add","path":"/y"}]`))
	if err == nil {
		t.Fatal("expected missing value error")
	}
	pe := err.(*patchError)
	if pe.Index != 0 {
		t.Errorf("index: got %d want 0", pe.Index)
	}
}

func TestApply_AddValueNull(t *testing.T) {
	out, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"add","path":"/y","value":null}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `{"x":1,"y":null}` {
		t.Errorf("add null: got %s", got)
	}
}

func TestApply_EmptyPatch(t *testing.T) {
	out, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[]`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(out); got != `{"x":1}` {
		t.Errorf("empty patch: got %s", got)
	}
}

func TestApply_PartialFailureNoSideEffect(t *testing.T) {
	doc := parseJSON(`{"a":1,"b":2}`)
	out, err := Apply(doc, opsFromJSON(`[{"op":"replace","path":"/a","value":99},{"op":"replace","path":"/missing","value":0}]`))
	if err == nil {
		t.Fatal("expected error on second op")
	}
	pe := err.(*patchError)
	if pe.Index != 1 {
		t.Errorf("index: got %d want 1", pe.Index)
	}
	if got := mustJSON(out); got != `{"a":1,"b":2}` {
		t.Errorf("partial side effect: got %s", got)
	}
}
