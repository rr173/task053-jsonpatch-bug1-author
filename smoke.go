package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
)

// runSmoke exercises the patch engine directly (pure, fresh state per case) and
// the HTTP layer via a throwaway httptest server. It exits non-zero on any
// failed check. No global state is shared between cases.
func runSmoke() error {
	var problems []string
	check := func(cond bool, msg string) {
		if !cond {
			problems = append(problems, msg)
		}
	}

	// 1. replace + add-append; original doc must stay unchanged.
	doc1 := parseJSON(`{"a":{"b":[1,2,3]},"c":"x"}`)
	out1, err := Apply(doc1, opsFromJSON(`[{"op":"replace","path":"/c","value":"y"},{"op":"add","path":"/a/b/-","value":4}]`))
	check(err == nil, fmt.Sprintf("patch1: unexpected error %v", err))
	check(mustJSON(out1) == `{"a":{"b":[1,2,3,4]},"c":"y"}`, "patch1 result: "+mustJSON(out1))
	check(mustJSON(doc1) == `{"a":{"b":[1,2,3]},"c":"x"}`, "patch1 original mutated")

	// 2. test passes then remove.
	out2, err := Apply(parseJSON(`{"a":{"b":[1,2,3,4]},"c":"y"}`), opsFromJSON(`[{"op":"test","path":"/a/b/0","value":1},{"op":"remove","path":"/a/b/1"}]`))
	check(err == nil, fmt.Sprintf("patch2: unexpected error %v", err))
	check(mustJSON(out2) == `{"a":{"b":[1,3,4]},"c":"y"}`, "patch2 result: "+mustJSON(out2))

	// 3. test fails -> rollback, error index 0.
	out3, err := Apply(parseJSON(`{"c":"y","a":[1]}`), opsFromJSON(`[{"op":"test","path":"/c","value":"WRONG"},{"op":"remove","path":"/a"}]`))
	check(err != nil, "patch3: expected error")
	check(mustJSON(out3) == `{"a":[1],"c":"y"}`, "patch3 original mutated on rollback")
	if pe, ok := err.(*patchError); ok {
		check(pe.Index == 0, fmt.Sprintf("patch3 index: want 0 got %d", pe.Index))
		check(pe.Reason == "test failed", "patch3 reason: "+pe.Reason)
	} else {
		check(false, "patch3: error not *patchError")
	}

	// 4. path not found -> rollback.
	out4, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"replace","path":"/nope","value":1}]`))
	check(err != nil, "patch4: expected error")
	check(mustJSON(out4) == `{"x":1}`, "patch4 result should be original: "+mustJSON(out4))

	// 5. array index bounds.
	if _, err := Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"add","path":"/5","value":30}]`)); err == nil {
		check(false, "patch5a: expected out-of-range error")
	}
	out5b, _ := Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"add","path":"/2","value":30}]`))
	check(mustJSON(out5b) == `[10,20,30]`, "patch5b result: "+mustJSON(out5b))
	out5c, _ := Apply(parseJSON(`[10,20]`), opsFromJSON(`[{"op":"add","path":"/-","value":40}]`))
	check(mustJSON(out5c) == `[10,20,40]`, "patch5c result: "+mustJSON(out5c))

	// 6. move into own descendant -> conflict.
	out6, err := Apply(parseJSON(`{"a":{"x":1}}`), opsFromJSON(`[{"op":"move","from":"/a","path":"/a/y"}]`))
	check(err != nil, "patch6: expected move conflict")
	check(mustJSON(out6) == `{"a":{"x":1}}`, "patch6 original mutated on conflict")
	if pe, ok := err.(*patchError); ok {
		check(pe.Index == 0, fmt.Sprintf("patch6 index: want 0 got %d", pe.Index))
	}

	// 7. root replace and root remove.
	out7a, _ := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"add","path":"","value":[1,2,3]}]`))
	check(mustJSON(out7a) == `[1,2,3]`, "patch7a result: "+mustJSON(out7a))
	if _, err := Apply(parseJSON(`{"x":1}`), opsFromJSON(`[{"op":"remove","path":""}]`)); err == nil {
		check(false, "patch7b: expected cannot-remove-root error")
	}

	// 8. pointer escapes ~1 and ~0.
	out8, _ := Apply(parseJSON(`{"a/b":1,"c~d":2}`), opsFromJSON(`[{"op":"replace","path":"/a~1b","value":9},{"op":"replace","path":"/c~0d","value":8}]`))
	check(mustJSON(out8) == `{"a/b":9,"c~d":8}`, "patch8 result: "+mustJSON(out8))

	// 9. move success (non-conflicting).
	out9, _ := Apply(parseJSON(`{"a":1,"b":2}`), opsFromJSON(`[{"op":"move","from":"/a","path":"/c"}]`))
	check(mustJSON(out9) == `{"b":2,"c":1}`, "patch9 result: "+mustJSON(out9))

	// 10. copy is deep (mutating the copy must not affect the source).
	out10, _ := Apply(parseJSON(`{"a":[1,2]}`), opsFromJSON(`[{"op":"copy","from":"/a","path":"/b"}]`))
	check(mustJSON(out10) == `{"a":[1,2],"b":[1,2]}`, "patch10 result: "+mustJSON(out10))
	out10b, _ := Apply(out10, opsFromJSON(`[{"op":"add","path":"/b/-","value":99}]`))
	check(mustJSON(out10b) == `{"a":[1,2],"b":[1,2,99]}`, "patch10b copy not deep: "+mustJSON(out10b))

	// 11. boolean value stays a Go bool (not a numeric type).
	out11, _ := Apply(parseJSON(`{"flag":false}`), opsFromJSON(`[{"op":"replace","path":"/flag","value":true}]`))
	if m, ok := out11.(map[string]interface{}); ok {
		// JSON booleans decode to Go bool; compare directly, not via a numeric helper.
		flag, isBool := m["flag"].(bool)
		check(isBool && flag, "patch11: flag should be bool true")
	} else {
		check(false, "patch11: result not an object")
	}

	// 12. partial failure: first op succeeds, second fails -> full rollback.
	doc12 := parseJSON(`{"a":1,"b":2}`)
	out12, err := Apply(doc12, opsFromJSON(`[{"op":"replace","path":"/a","value":99},{"op":"replace","path":"/missing","value":0}]`))
	check(err != nil, "patch12: expected error on second op")
	if pe, ok := err.(*patchError); ok {
		check(pe.Index == 1, fmt.Sprintf("patch12 index: want 1 got %d", pe.Index))
	}
	check(mustJSON(out12) == `{"a":1,"b":2}`, "patch12 partial side effect: "+mustJSON(out12))

	// 13. HTTP round-trip via a fresh httptest server (isolated state).
	if perr := smokeHTTP(check); perr != "" {
		problems = append(problems, perr)
	}

	if len(problems) > 0 {
		return fmt.Errorf("smoke failed: %s", strings.Join(problems, "; "))
	}
	return nil
}

func smokeHTTP(check func(bool, string)) string {
	srv := httptest.NewServer(newServer(NewStore()))
	defer srv.Close()

	// create
	body, status := doRequest("POST", srv.URL+"/documents", `{"a":{"b":[1,2,3]},"c":"x"}`)
	check(status == 200, "http create status: "+strconv.Itoa(status))
	var cr struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &cr); err != nil {
		return fmt.Sprintf("http create decode: %v (body %s)", err, body)
	}
	check(cr.ID != "", "http create: empty id")
	id := cr.ID

	// patch success
	body, status = doRequest("PATCH", srv.URL+"/documents/"+id, `[{"op":"replace","path":"/c","value":"y"},{"op":"add","path":"/a/b/-","value":4}]`)
	check(status == 200, "http patch status: "+strconv.Itoa(status))

	// get reflects patch
	body, status = doRequest("GET", srv.URL+"/documents/"+id, "")
	check(status == 200, "http get status: "+strconv.Itoa(status))
	check(strings.Contains(body, `"c":"y"`), "http get: c not patched")
	check(strings.Contains(body, `[1,2,3,4]`), "http get: array not appended ("+body+")")

	// patch failure -> 422 with index, document unchanged
	body, status = doRequest("PATCH", srv.URL+"/documents/"+id, `[{"op":"test","path":"/c","value":"WRONG"},{"op":"remove","path":"/a"}]`)
	check(status == 422, "http patch-fail status: "+strconv.Itoa(status))
	check(strings.Contains(body, `"index":0`), "http patch-fail: index 0 missing ("+body+")")

	// document unchanged after rollback
	body, _ = doRequest("GET", srv.URL+"/documents/"+id, "")
	check(strings.Contains(body, `"c":"y"`), "http: doc changed after rollback")

	// delete then get -> 404
	_, status = doRequest("DELETE", srv.URL+"/documents/"+id, "")
	check(status == 204, "http delete status: "+strconv.Itoa(status))
	_, status = doRequest("GET", srv.URL+"/documents/"+id, "")
	check(status == 404, "http get-after-delete status: "+strconv.Itoa(status))

	// healthz
	body, status = doRequest("GET", srv.URL+"/healthz", "")
	check(status == 200, "http healthz status: "+strconv.Itoa(status))
	check(strings.Contains(body, `"status":"ok"`), "http healthz body: "+body)

	// invalid / non-array bodies -> 400 (fresh doc for the patch case)
	body, _ = doRequest("POST", srv.URL+"/documents", `{"x":1}`)
	var cr2 struct {
		ID string `json:"id"`
	}
	json.Unmarshal([]byte(body), &cr2)
	_, status = doRequest("POST", srv.URL+"/documents", `{not json`)
	check(status == 400, "http invalid-create status: "+strconv.Itoa(status))
	_, status = doRequest("PATCH", srv.URL+"/documents/"+cr2.ID, `{"op":"add"}`)
	check(status == 400, "http non-array patch status: "+strconv.Itoa(status))

	return ""
}

func doRequest(method, url, body string) (string, int) {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		return "", -1
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", -1
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), resp.StatusCode
}

// helpers shared with tests ------------------------------------------------

func parseJSON(s string) interface{} {
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		panic(err)
	}
	return v
}

func opsFromJSON(s string) []json.RawMessage {
	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		panic(err)
	}
	return raw
}

func mustJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
