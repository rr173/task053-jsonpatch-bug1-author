package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func newServer(store *Store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz)
	mux.HandleFunc("/documents", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		createDocument(w, r, store)
	})
	mux.HandleFunc("/documents/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/documents/")
		if id == "" || strings.Contains(id, "/") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		switch r.Method {
		case http.MethodGet:
			getDocument(w, r, store, id)
		case http.MethodPatch:
			patchDocument(w, r, store, id)
		case http.MethodDelete:
			deleteDocument(w, r, store, id)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})
	return mux
}

func healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func createDocument(w http.ResponseWriter, r *http.Request, store *Store) {
	var doc interface{}
	if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	id := store.Create(doc)
	writeJSON(w, http.StatusOK, map[string]interface{}{"id": id, "document": doc})
}

func getDocument(w http.ResponseWriter, r *http.Request, store *Store, id string) {
	doc, ok := store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "document not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"document": doc})
}

func patchDocument(w http.ResponseWriter, r *http.Request, store *Store, id string) {
	var rawOps []json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&rawOps); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if rawOps == nil {
		// A JSON null body is not an array; only a JSON array is a valid patch.
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	newDoc, err := store.Patch(id, rawOps)
	if err != nil {
		if errors.Is(err, errDocNotFound) {
			writeError(w, http.StatusNotFound, "document not found")
			return
		}
		if pe, ok := err.(*patchError); ok {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]interface{}{
				"error": pe.Reason,
				"index": pe.Index,
			})
			return
		}
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"document": newDoc})
}

func deleteDocument(w http.ResponseWriter, r *http.Request, store *Store, id string) {
	if !store.Delete(id) {
		writeError(w, http.StatusNotFound, "document not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
