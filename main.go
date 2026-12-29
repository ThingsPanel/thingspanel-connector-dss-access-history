// SPDX-License-Identifier: MIT
// Copyright (c) 2026 ThingsPanel contributors
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type handler struct{ wake chan struct{} }

func (h *handler) FormConfig(context.Context) (sdk.FormConfig, error) {
	properties := map[string]any{}
	for _, k := range []string{"base_url", "username", "password", "dss_build", "channel_id", "start_unix"} {
		f := map[string]any{"type": "string", "title": k}
		if k == "password" {
			f["inputType"] = "password"
		}
		properties[k] = f
	}
	properties["dss_product"] = map[string]any{"type": "string", "title": "实际DSS产品全名（不表示已验证）"}
	properties["api_profile"] = map[string]any{"type": "string", "enum": []string{"community-history-v1"}, "default": "community-history-v1", "title": "实验接口配置，不是产品版本认证"}
	properties["allow_history_query"] = map[string]any{"type": "boolean", "title": "授权绑定设备按需历史查询", "default": false}
	return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "DSS门禁历史（社区实验，手填已知门ID）", "properties": properties, "required": []string{"base_url", "username", "password", "dss_build", "channel_id", "start_unix"}}}, nil
}
func (h *handler) FormConfigFor(ctx context.Context, r sdk.FormConfigRequest) (sdk.FormConfig, error) {
	if r.FormType == "CFG" {
		return sdk.FormConfig{Schema: map[string]any{"type": "object", "properties": map[string]any{}}}, nil
	}
	return h.FormConfig(ctx)
}
func (h *handler) RawFormDataFor(_ context.Context, r sdk.FormConfigRequest) (any, bool, error) {
	if r.FormType == "VCRT" {
		return map[string]any{}, true, nil
	}
	return nil, false, nil
}
func (h *handler) ListDevices(_ context.Context, r sdk.DeviceListRequest) (sdk.DeviceListResponse, error) {
	var m map[string]any
	if json.Unmarshal([]byte(r.Voucher), &m) != nil {
		return sdk.DeviceListResponse{}, errors.New("invalid configuration")
	}
	c, err := configuration(m)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	if r.Page < 0 || r.PageSize < 0 || r.PageSize > 1000 {
		return sdk.DeviceListResponse{}, errors.New("invalid page")
	}
	if r.Page > 1 {
		return sdk.DeviceListResponse{Total: 1, List: []sdk.DiscoveredDevice{}}, nil
	}
	// User-specified channel only: this does not query a DSS inventory endpoint.
	id := keyed([]byte("dss-access-configured-channel"), c.Base, c.User, c.Channel)
	return sdk.DeviceListResponse{Total: 1, List: []sdk.DiscoveredDevice{{DeviceNumber: "dss-access-" + id, DeviceName: "已配置门禁历史通道", Description: "手填ID，尚未验证DSS门点存在", ProtocolConfig: "{}"}}}, nil
}
func (h *handler) OnEvent(context.Context, sdk.EventNotification) error {
	select {
	case h.wake <- struct{}{}:
	default:
	}
	return nil
}
func object(v any) (map[string]any, error) {
	if m, ok := v.(map[string]any); ok {
		return m, nil
	}
	if s, ok := v.(string); ok {
		var m map[string]any
		e := json.Unmarshal([]byte(s), &m)
		if e == nil && m != nil {
			return m, nil
		}
	}
	return nil, errors.New("platform configuration invalid")
}
func snapshot(ctx context.Context, p *sdk.PlatformClient) ([]map[string]any, error) {
	b, e := p.ServiceAccessList(ctx)
	if e != nil {
		return nil, e
	}
	var a []map[string]any
	if json.Unmarshal(b, &a) != nil {
		return nil, errors.New("platform snapshot invalid")
	}
	return a, nil
}
func collect(ctx context.Context, info sdk.ConnectorInfo, p *sdk.PlatformClient, root string, key []byte, memory *memoryStore) error {
	accesses, err := snapshot(ctx, p)
	if err != nil {
		return err
	}
	if root == ":memory:" {
		active := map[string]bool{}
		for _, a := range accesses {
			cfg, x := object(a["voucher"])
			if x != nil {
				continue
			}
			b, _ := json.Marshal(cfg)
			devices, _ := a["devices"].([]any)
			for _, raw := range devices {
				dev, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				id := str(dev, "id")
				if id != "" {
					active[keyed(key, info.InstanceID, id, string(b))] = true
				}
			}
		}
		memory.prune(active)
	}
	for _, a := range accesses {
		cfg, err := object(a["voucher"])
		if err != nil {
			return err
		}
		c, err := configuration(cfg)
		if err != nil {
			return err
		}
		devices, _ := a["devices"].([]any)
		for _, raw := range devices {
			dev, ok := raw.(map[string]any)
			if !ok {
				return errors.New("binding invalid")
			}
			id := str(dev, "id")
			v, err := object(dev["voucher"])
			if err != nil {
				return err
			}
			token := str(v, "username")
			if id == "" || token == "" {
				return errors.New("binding identity missing")
			}
			// Bind state to managed platform device, origin, username, build and config.
			b, _ := json.Marshal(cfg)
			scope := keyed(key, info.InstanceID, id, string(b))
			e, err := memory.obtain(scope, root, key)
			if err != nil {
				return err
			}
			opts := mqtt.NewClientOptions().AddBroker(info.MQTTBroker).SetClientID("dss-access-" + scope[:24]).SetUsername(token).SetConnectTimeout(5 * time.Second).SetAutoReconnect(false)
			m := mqtt.NewClient(opts)
			t := m.Connect()
			if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
				m.Disconnect(0)
				return errors.New("MQTT connect failed")
			}
			cclient := newClient(c)
			err = e.poll(ctx, c, time.Now().Unix(), cclient.page, func(payload map[string]any) error {
				// Recheck the authoritative binding before every emission. A failed read
				// fails closed; raw callback bodies never grant device credentials.
				fresh, x := snapshot(ctx, p)
				if x != nil {
					return errors.New("binding recheck failed")
				}
				valid := false
				for _, fa := range fresh {
					fc, x := object(fa["voucher"])
					if x != nil {
						continue
					}
					fb, _ := json.Marshal(fc)
					if string(fb) != string(b) {
						continue
					}
					ds, _ := fa["devices"].([]any)
					for _, d := range ds {
						dm, _ := d.(map[string]any)
						dv, x := object(dm["voucher"])
						if x == nil && str(dm, "id") == id && str(dv, "username") == token {
							valid = true
						}
					}
				}
				if !valid {
					return errors.New("binding removed or changed")
				}
				data, _ := json.Marshal(payload)
				t := m.Publish("devices/telemetry", 1, false, data)
				if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
					return errors.New("MQTT publish unacknowledged")
				}
				return nil
			})
			m.Disconnect(250)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
func main() {
	info := sdk.FromEnv()
	root := os.Getenv("DSS_STATE_DIR")
	key := []byte(os.Getenv("DSS_PRIVACY_KEY"))
	if info.ServiceIdentifier != "dss-access-history" || info.InstanceID == "" || info.BackendURL == "" || info.MQTTBroker == "" || root == "" || len(key) < 32 {
		fmt.Fprintln(os.Stderr, "managed identity, MQTT, DSS_STATE_DIR and >=32-byte DSS_PRIVACY_KEY required")
		os.Exit(1)
	}
	h := &handler{wake: make(chan struct{}, 1)}
	s := sdk.NewServer(info, h)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go runQueryBridge(ctx, info, s.Platform())
	go func() {
		memory := &memoryStore{}
		interval := 30 * time.Second
		if raw := os.Getenv("DSS_POLL_INTERVAL"); raw != "" {
			if d, e := time.ParseDuration(raw); e == nil && d >= time.Second {
				interval = d
			}
		}
		timer := time.NewTicker(interval)
		defer timer.Stop()
		for {
			if err := collect(ctx, info, s.Platform(), root, key, memory); err != nil {
				slog.Warn("history cycle incomplete; cursor retained", "reason", safeReason(err))
				if sdk.IsAuthFailure(err) {
					stop()
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			case <-h.wake:
			}
		}
	}()
	if err := s.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "SDK server stopped")
		os.Exit(1)
	}
}

// Never log provider errors or configuration strings, even from future clients.
func safeReason(error) string { return "upstream, binding, delivery or state validation failed" }
