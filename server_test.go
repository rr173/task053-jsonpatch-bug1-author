package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer() *httptest.Server {
	return httptest.NewServer(newServer(NewStore()))
}

func doReq(t *testing.T, method, url, body string) (string, int) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), resp.StatusCode
}

func TestServer_CreateGetPatchDelete(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()

	body, status := doReq(t, "POST", srv.URL+"/documents", `{"a":{"b":[1,2,3]},"c":"x"}`)
	if status != 200 {
		t.Fatalf("create status: got %d body %s", status, body)
	}
	var cr struct {
		ID       string          `json:"id"`
		Document json.RawMessage `json:"document"`
	}
	if err := json.Unmarshal([]byte(body), &cr); err != nil {
		t.Fatal(err)
	}
	if cr.ID == "" {
		t.Fatal("empty id")
	}
	id := cr.ID

	body, status = doReq(t, "PATCH", srv.URL+"/documents/"+id, `[{"op":"replace","path":"/c","value":"y"},{"op":"add","path":"/a/b/-","value":4}]`)
	if status != 200 {
		t.Fatalf("patch status: got %d body %s", status, body)
	}

	body, status = doReq(t, "GET", srv.URL+"/documents/"+id, "")
	if status != 200 {
		t.Fatalf("get status: got %d", status)
	}
	if !strings.Contains(body, `"c":"y"`) || !strings.Contains(body, `[1,2,3,4]`) {
		t.Errorf("get body unexpected: %s", body)
	}

	body, status = doReq(t, "PATCH", srv.URL+"/documents/"+id, `[{"op":"test","path":"/c","value":"WRONG"},{"op":"remove","path":"/a"}]`)
	if status != 422 {
		t.Fatalf("patch-fail status: got %d body %s", status, body)
	}
	if !strings.Contains(body, `"index":0`) {
		t.Errorf("patch-fail body missing index 0: %s", body)
	}
	body, _ = doReq(t, "GET", srv.URL+"/documents/"+id, "")
	if !strings.Contains(body, `"c":"y"`) {
		t.Errorf("doc changed after rollback: %s", body)
	}

	_, status = doReq(t, "DELETE", srv.URL+"/documents/"+id, "")
	if status != 204 {
		t.Fatalf("delete status: got %d", status)
	}
	_, status = doReq(t, "GET", srv.URL+"/documents/"+id, "")
	if status != 404 {
		t.Errorf("get-after-delete status: got %d want 404", status)
	}
	_, status = doReq(t, "PATCH", srv.URL+"/documents/"+id, `[]`)
	if status != 404 {
		t.Errorf("patch-after-delete status: got %d want 404", status)
	}
	_, status = doReq(t, "DELETE", srv.URL+"/documents/"+id, "")
	if status != 404 {
		t.Errorf("delete-after-delete status: got %d want 404", status)
	}
}

func TestServer_InvalidBodies(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()

	_, status := doReq(t, "POST", srv.URL+"/documents", `{not json`)
	if status != 400 {
		t.Errorf("invalid create: got %d want 400", status)
	}
	body, _ := doReq(t, "POST", srv.URL+"/documents", `{"x":1}`)
	var cr struct {
		ID string `json:"id"`
	}
	json.Unmarshal([]byte(body), &cr)

	_, status = doReq(t, "PATCH", srv.URL+"/documents/"+cr.ID, `{"op":"add"}`)
	if status != 400 {
		t.Errorf("non-array patch: got %d want 400", status)
	}
	_, status = doReq(t, "PATCH", srv.URL+"/documents/"+cr.ID, `[not json`)
	if status != 400 {
		t.Errorf("invalid patch: got %d want 400", status)
	}
}

func TestServer_Healthz(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	body, status := doReq(t, "GET", srv.URL+"/healthz", "")
	if status != 200 {
		t.Fatalf("healthz status: got %d", status)
	}
	if !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("healthz body: %s", body)
	}
}

func TestServer_ScalarDocument(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	body, _ := doReq(t, "POST", srv.URL+"/documents", `42`)
	var cr struct {
		ID       string          `json:"id"`
		Document json.RawMessage `json:"document"`
	}
	json.Unmarshal([]byte(body), &cr)
	if string(cr.Document) != "42" {
		t.Errorf("scalar doc: got %s", cr.Document)
	}
	body, status := doReq(t, "PATCH", srv.URL+"/documents/"+cr.ID, `[{"op":"replace","path":"","value":"hi"}]`)
	if status != 200 {
		t.Fatalf("scalar replace status: got %d body %s", status, body)
	}
	if !strings.Contains(body, `"hi"`) {
		t.Errorf("scalar replace body: %s", body)
	}
}
