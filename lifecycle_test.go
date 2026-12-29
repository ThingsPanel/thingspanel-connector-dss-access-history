// SPDX-License-Identifier: MIT
package main

import (
	"context"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLifecycleCallbacksWakeWithoutGrantingCredentials(t *testing.T) {
	h := &handler{wake: make(chan struct{}, 1)}
	ctx := context.Background()
	steps := []func() error{
		func() error {
			return h.OnEvent(ctx, sdk.EventNotification{DeviceID: "untrusted-id", EventType: "service_access.updated", Payload: map[string]any{"access_token": "untrusted-token"}})
		},
		func() error { return h.OnDisconnect(ctx, sdk.DisconnectRequest{DeviceID: "untrusted-id"}) },
	}

	for i, call := range steps {
		if err := call(); err != nil {
			t.Fatal(i, err)
		}
		select {
		case <-h.wake:
		default:
			t.Fatalf("callback %d did not schedule refresh", i)
		}
	}
	// No callbacks block while a refresh is already pending.
	for _, call := range steps {
		if err := call(); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.wake) != 1 {
		t.Fatal("notification not coalesced")
	}
	// handler has no binding/token cache: only the worker can obtain credentials
	// through the managed API. No payload values survive this callback sequence.
}
func TestSDKHTTPDisconnectAndNotifications(t *testing.T) {
	h := &handler{wake: make(chan struct{}, 1)}
	server := sdk.NewServer(sdk.ConnectorInfo{ServiceIdentifier: "dss-access-history"}, h)
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/device/disconnect", `{"device_id":"test"}`},
		{sdk.PluginNotificationPath, `{"device_id":"test","event_type":"service_access.updated","payload":{"access_token":"untrusted"}}`},
		{sdk.LegacyNotificationPath, `{"message_type":"1","message":"{\"device_id\":\"test\",\"access_token\":\"untrusted\"}"}`},
	} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
		if response.Code != 200 || !strings.Contains(response.Body.String(), `"ok":true`) {
			t.Fatalf("%s got %d", tc.path, response.Code)
		}
		select {
		case <-h.wake:
		default:
			t.Fatal("HTTP callback did not wake worker")
		}
	}

	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/device/disconnect", strings.NewReader(`invalid`)))
	if response.Code != 400 {
		t.Fatal("invalid body accepted", response.Code)
	}
	select {
	case <-h.wake:
		t.Fatal("malformed callback woke worker")
	default:
	}
	// No write/control support is introduced by lifecycle compatibility.
	response = httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/device/command", strings.NewReader(`{"device_id":"test","command":{"open":true}}`)))
	if response.Code != 501 {
		t.Fatal("unexpected control capability", response.Code)
	}
}
