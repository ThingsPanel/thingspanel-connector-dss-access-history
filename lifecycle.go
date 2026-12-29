// SPDX-License-Identifier: MIT
// Copyright (c) 2026 ThingsPanel contributors
package main

import (
	"context"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

// Disconnect is part of SDK v1.1.0's HTTP contract. Like notifications, it
// schedules a managed binding refresh and never trusts callback credentials.
func (h *handler) OnDisconnect(ctx context.Context, _ sdk.DisconnectRequest) error {
	return h.OnEvent(ctx, sdk.EventNotification{})
}

var _ sdk.DisconnectHandler = (*handler)(nil)
var _ sdk.NotificationHandler = (*handler)(nil)
