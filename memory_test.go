// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryModeIsolationUnbindAndRestart(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	store := &memoryStore{}
	first, err := store.obtain("scope-a", ":memory:", key)
	if err != nil {
		t.Fatal(err)
	}
	c := config{Start: 100, Channel: "door"}
	count := 0
	fetch := func(context.Context, int64, int64, int, int) ([]record, error) {
		return []record{{ID: json.RawMessage(`"event"`), At: json.Number("120"), Channel: "door"}}, nil
	}
	emit := func(map[string]any) error { count++; return nil }
	if err = first.poll(context.Background(), c, 200, fetch, emit); err != nil {
		t.Fatal(err)
	}
	again, _ := store.obtain("scope-a", ":memory:", key)
	if again != first {
		t.Fatal("memory lost between polls")
	}
	if err = again.poll(context.Background(), c, 201, fetch, emit); err != nil || count != 1 {
		t.Fatal("memory dedup", err, count)
	}
	second, _ := store.obtain("scope-b", ":memory:", key)
	if err = second.poll(context.Background(), c, 201, fetch, emit); err != nil || count != 2 {
		t.Fatal("scope isolation", err, count)
	}
	store.prune(map[string]bool{"scope-b": true})
	if len(store.states) != 1 || store.states["scope-a"] != nil {
		t.Fatal("unbound scope retained")
	}
	rebinding, _ := store.obtain("scope-a", ":memory:", key)
	if err = rebinding.poll(context.Background(), c, 201, fetch, emit); err != nil || count != 3 {
		t.Fatal("rebinding must start fresh", err, count)
	}
	restarted := &memoryStore{}
	fresh, _ := restarted.obtain("scope-a", ":memory:", key)
	if err = fresh.poll(context.Background(), c, 201, fetch, emit); err != nil || count != 4 {
		t.Fatal("restart replay", err, count)
	}
}
func TestPersistentModeStillRestores(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	root := filepath.Join(t.TempDir(), "state")
	store := &memoryStore{}
	e, err := store.obtain("a", root, key)
	if err != nil {
		t.Fatal(err)
	}
	e.State.Cursor = 123
	e.State.Seen["key"] = 120
	if err = e.save(); err != nil {
		t.Fatal(err)
	}
	e2, err := (&memoryStore{}).obtain("a", root, key)
	if err != nil || e2.State.Cursor != 123 || e2.State.Seen["key"] != 120 {
		t.Fatal("persistent regression", err)
	}
}
