package main

import (
	"encoding/json"
	"errors"
	"strconv"
	"sync"
)

var errDocNotFound = errors.New("document not found")

// Store is a thread-safe in-memory store of JSON documents keyed by an
// auto-incrementing ID assigned at creation time.
type Store struct {
	mu   sync.Mutex
	docs map[string]interface{}
	next uint64
}

func NewStore() *Store {
	return &Store{docs: make(map[string]interface{})}
}

func (s *Store) Create(doc interface{}) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	id := strconv.FormatUint(s.next, 10)
	s.docs[id] = doc
	return id
}

func (s *Store) Get(id string) (interface{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[id]
	return doc, ok
}

// Patch atomically applies ops to the document with the given id. The stored
// document is replaced only when every operation succeeds; on failure it is
// left untouched and the original document is returned to the caller.
func (s *Store) Patch(id string, ops []json.RawMessage) (interface{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[id]
	if !ok {
		return nil, errDocNotFound
	}
	newDoc, err := Apply(doc, ops)
	if err != nil {
		return doc, err
	}
	s.docs[id] = newDoc
	return newDoc, nil
}

func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.docs[id]; !ok {
		return false
	}
	delete(s.docs, id)
	return true
}
