// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoveryPagesPrivacy(t *testing.T) {
	e := &engine{File: filepath.Join(t.TempDir(), "state"), Key: []byte(strings.Repeat("k", 32)), Scope: "scope", PageSize: 2}
	if err := e.load(); err != nil {
		t.Fatal(err)
	}
	c := config{Start: 100, Channel: "door"}
	n := 0
	calls := 0
	row := record{ID: json.RawMessage(`"private-id"`), At: json.Number("120"), Channel: "door"}
	fetch := func(_ context.Context, a, b int64, p, s int) ([]record, error) {
		calls++
		if p == 1 {
			return []record{row, row}, nil
		}
		return []record{}, nil
	}
	emit := func(m map[string]any) error {
		n++
		b, _ := json.Marshal(m)
		if strings.Contains(string(b), "private-id") || strings.Contains(string(b), "door") {
			t.Fatal("privacy leak")
		}
		return nil
	}
	if err := e.poll(context.Background(), c, 200, fetch, emit); err != nil {
		t.Fatal(err)
	}
	if n != 1 || calls != 2 || e.State.Cursor != 195 {
		t.Fatal(n, calls, e.State)
	}
	next := &engine{File: e.File, Key: e.Key, Scope: e.Scope, PageSize: 2}
	if err := next.load(); err != nil {
		t.Fatal(err)
	}
	if err := next.poll(context.Background(), c, 201, fetch, emit); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatal("duplicate after restart")
	}
	row.ID = json.RawMessage(`"second"`)
	before := next.State.Cursor
	if err := next.poll(context.Background(), c, 202, fetch, func(map[string]any) error { return errors.New("publish failed") }); err == nil || next.State.Cursor != before {
		t.Fatal("advanced after failure")
	}
	if err := next.poll(context.Background(), c, 203, fetch, emit); err != nil || n != 2 {
		t.Fatal(err, n)
	}
}
func TestPageLimitAndInvalid(t *testing.T) {
	e := &engine{File: filepath.Join(t.TempDir(), "state"), Key: []byte(strings.Repeat("k", 32)), Scope: "s", PageSize: 1, MaxPages: 2}
	_ = e.load()
	c := config{Start: 100, Channel: "d"}
	fetch := func(context.Context, int64, int64, int, int) ([]record, error) {
		return []record{{ID: json.RawMessage(`"id"`), At: json.Number("110"), Channel: "d"}}, nil
	}
	if err := e.poll(context.Background(), c, 200, fetch, func(map[string]any) error { return nil }); err == nil || e.State.Cursor != 0 {
		t.Fatal("unbounded paging")
	}
	if _, err := configuration(map[string]any{"base_url": "http://example.test"}); err == nil {
		t.Fatal("accepted HTTP")
	}
}
