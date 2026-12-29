// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// All replies below are synthetic. These tests are not manufacturer evidence.
func TestSessionReloginAndFieldContract(t *testing.T) {
	cases := []struct {
		name           string
		failStatus     int
		alwaysFail     bool
		businessReject bool
		millis         bool
		wantError      bool
		wantLogins     int
	}{
		{name: "valid seconds", wantLogins: 1},
		{name: "401 bounded recovery", failStatus: 401, wantLogins: 2},
		{name: "persistent 401", failStatus: 401, alwaysFail: true, wantError: true, wantLogins: 2},
		{name: "403 no relogin", failStatus: 403, wantError: true, wantLogins: 1},
		{name: "login business denied with token", businessReject: true, wantError: true, wantLogins: 1},
		{name: "millisecond alarmTime rejected", millis: true, wantError: true, wantLogins: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logins, calls := 0, 0
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if r.URL.Path == authPath {
					if _, ok := body["signature"]; !ok {
						logins++
						w.WriteHeader(401)
						_, _ = w.Write([]byte(`{"realm":"synthetic","randomKey":"synthetic"}`))
						return
					}
					code := 1000
					if tc.businessReject {
						code = 4000
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "token": "synthetic-token"})
					return
				}
				if r.URL.Path != historyPath {
					t.Error("unexpected endpoint")
					w.WriteHeader(404)
					return
				}
				calls++
				if r.Header.Get("X-Subject-Token") != "synthetic-token" {
					t.Error("token missing")
				}
				if body["startTime"] != "1700000000" || body["endTime"] != "1700000100" || body["page"] != "1" || body["pageSize"] != "100" {
					t.Error("window/page must be string Unix seconds")
				}
				if tc.failStatus != 0 && (calls == 1 || tc.alwaysFail) {
					w.WriteHeader(tc.failStatus)
					_, _ = w.Write([]byte(`{}`))
					return
				}
				at := int64(1700000010)
				if tc.millis {
					at *= 1000
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 1000, "data": map[string]any{"pageData": []any{map[string]any{"id": "synthetic-id", "channelId": "door", "alarmTime": at}}}})
			}))
			defer srv.Close()
			c := newClient(config{Base: srv.URL, User: "synthetic-user", Password: "synthetic-password"})
			c.http = srv.Client()
			rows, e := c.page(context.Background(), 1700000000, 1700000100, 1, 100)
			if (e != nil) != tc.wantError || logins != tc.wantLogins {
				t.Fatal("session result", e, logins)
			}
			if !tc.wantError && (len(rows) != 1 || rows[0].At.String() != strconv.FormatInt(1700000010, 10)) {
				t.Fatal("time contract")
			}
		})
	}
}
func TestUnsupportedProfileRejected(t *testing.T) {
	m := map[string]any{"base_url": "https://example.test", "username": "u", "password": "p", "channel_id": "d", "dss_build": "unknown", "start_unix": "100", "api_profile": "official-v8.9"}
	if _, e := configuration(m); e == nil {
		t.Fatal("unimplemented version profile accepted")
	}
	delete(m, "api_profile")
	c, e := configuration(m)
	if e != nil || c.Profile != "community-history-v1" {
		t.Fatal("legacy configuration regression", e)
	}
}

func TestAlarmTimeQuotedSecondsContract(t *testing.T) {
	var r record
	if e := json.Unmarshal([]byte(`{"id":"synthetic","channelId":"door","alarmTime":"1700000010"}`), &r); e != nil {
		t.Fatal(e)
	}
	if at, e := r.At.Int64(); e != nil || at != 1700000010 {
		t.Fatal("quoted seconds invalid", e)
	}
}
