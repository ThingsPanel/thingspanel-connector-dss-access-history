// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"encoding/json"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQueryBoundsAndSchema(t *testing.T) {
	c := config{Start: 100}
	for _, s := range []string{`{"method":"door.open","params":{}}`, `{"method":"history.query","params":{"start_unix":99,"end_unix":120}}`, `{"method":"history.query","params":{"start_unix":100,"end_unix":9999}}`, `{"method":"history.query","params":{"start_unix":100,"end_unix":120,"url":"https://evil"}}`, `{"method":"history.query","params":{"start_unix":100,"end_unix":120}} {}`} {
		if _, e := decodeQuery([]byte(s), c, 200); e == nil {
			t.Fatal("accepted", s)
		}
	}
	if _, e := decodeQuery([]byte(`{"method":"history.query","params":{"start_unix":100,"end_unix":120}}`), c, 200); e != nil {
		t.Fatal(e)
	}
}
func TestQueryFreshPaginationAndPrivacy(t *testing.T) {
	calls := 0
	c := config{Channel: "door"}
	fetch := func(context.Context, int64, int64, int, int) ([]record, error) {
		calls++
		r := record{ID: json.RawMessage(`"secret"`), At: json.Number("110"), Channel: "door"}
		if calls == 1 {
			rows := make([]record, 100)
			for i := range rows {
				rows[i] = r
			}
			return rows, nil
		}
		return []record{{ID: json.RawMessage(`"other"`), At: json.Number("110"), Channel: "different-door"}}, nil
	}
	p, e := queryHistory(context.Background(), c, queryParams{100, 120}, fetch)
	if e != nil || p["dss_history_query_count"] != 1 || calls != 2 || len(p) != 3 {
		t.Fatal(e, p, calls)
	}
}
func TestQueryRequiresUniqueAuthorizedBinding(t *testing.T) {
	cfg := map[string]any{"base_url": "https://example.test", "username": "u", "password": "p", "channel_id": "d", "dss_build": "test", "start_unix": "100", "allow_history_query": false}
	devices := []any{map[string]any{"id": "id", "device_number": "number", "voucher": map[string]any{"username": "token"}}}
	access := map[string]any{"voucher": cfg, "devices": devices}
	a := []any{access}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-runtime" {
			t.Error("missing managed identity")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": a})
	}))
	defer s.Close()
	p := sdk.NewPlatformClient(sdk.ConnectorInfo{BackendURL: s.URL, ServiceIdentifier: "dss-access-history", RuntimeToken: "test-runtime"}, nil)
	if _, e := resolveQuery(context.Background(), p, "number"); e == nil {
		t.Fatal("default authorization bypass")
	}
	cfg["allow_history_query"] = true
	if _, e := resolveQuery(context.Background(), p, "number"); e != nil {
		t.Fatal(e)
	}
	if _, e := resolveQuery(context.Background(), p, "foreign"); e == nil {
		t.Fatal("foreign device accepted")
	}
	a = append(a, access)
	if _, e := resolveQuery(context.Background(), p, "number"); e == nil {
		t.Fatal("ambiguous binding accepted")
	}
}

func TestQueryErrorsNeverProduceSummary(t *testing.T) {
	c := config{Channel: "door"}
	q := queryParams{100, 120}
	invalid := func(context.Context, int64, int64, int, int) ([]record, error) {
		return []record{{ID: json.RawMessage(`"id"`), At: json.Number("999"), Channel: "door"}}, nil
	}
	if p, e := queryHistory(context.Background(), c, q, invalid); e == nil || p != nil {
		t.Fatal("invalid record reported success")
	}
	forever := func(context.Context, int64, int64, int, int) ([]record, error) {
		r := record{ID: json.RawMessage(`"id"`), At: json.Number("110"), Channel: "door"}
		rows := make([]record, 100)
		for i := range rows {
			rows[i] = r
		}
		return rows, nil
	}
	if p, e := queryHistory(context.Background(), c, q, forever); e == nil || p != nil {
		t.Fatal("page exhaustion reported success")
	}
}
