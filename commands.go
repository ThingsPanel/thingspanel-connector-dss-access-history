// SPDX-License-Identifier: MIT
// Copyright (c) 2026 ThingsPanel contributors
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

var topicPart = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

type queryParams struct {
	Start int64 `json:"start_unix"`
	End   int64 `json:"end_unix"`
}
type queryCommand struct {
	Method string      `json:"method"`
	Params queryParams `json:"params"`
}
type queryBinding struct {
	Config                   config
	ID, Number, Token, Stamp string
}

func queryAllowed(m map[string]any) bool {
	return m["allow_history_query"] == true || m["allow_history_query"] == "true"
}
func resolveQuery(ctx context.Context, p *sdk.PlatformClient, number string) (queryBinding, error) {
	a, err := snapshot(ctx, p)
	if err != nil {
		return queryBinding{}, errors.New("binding read failed")
	}
	var found []queryBinding
	for _, access := range a {
		cfg, err := object(access["voucher"])
		if err != nil {
			continue
		}
		devices, _ := access["devices"].([]any)
		for _, raw := range devices {
			d, ok := raw.(map[string]any)
			if !ok || str(d, "device_number") != number {
				continue
			}
			if !queryAllowed(cfg) {
				return queryBinding{}, errors.New("history query not authorized")
			}
			c, err := configuration(cfg)
			if err != nil {
				return queryBinding{}, errors.New("binding config invalid")
			}
			v, err := object(d["voucher"])
			if err != nil || str(v, "username") == "" || str(d, "id") == "" {
				return queryBinding{}, errors.New("device credential unavailable")
			}
			b, _ := json.Marshal(cfg)
			found = append(found, queryBinding{Config: c, ID: str(d, "id"), Number: number, Token: str(v, "username"), Stamp: string(b)})
		}
	}
	if len(found) != 1 {
		return queryBinding{}, errors.New("device not uniquely bound")
	}
	return found[0], nil
}
func sameQueryBinding(a, b queryBinding) bool {
	return a.ID == b.ID && a.Number == b.Number && a.Token == b.Token && a.Stamp == b.Stamp
}
func decodeQuery(raw []byte, c config, now int64) (queryCommand, error) {
	var q queryCommand
	if len(raw) > 4096 {
		return q, errors.New("command too large")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		return q, errors.New("command schema invalid")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return q, errors.New("command trailing data")
	}
	if q.Method != "history.query" {
		return q, errors.New("unsupported method; door writes disabled")
	}
	if q.Params.Start < c.Start || q.Params.End < q.Params.Start || q.Params.End > now-5 || q.Params.End-q.Params.Start > 3600 {
		return q, errors.New("query window invalid (maximum one hour, before now minus five seconds)")
	}
	return q, nil
}

// Query is independent of the scheduled collector: it reads upstream pages
// afresh and never moves its watermarks or returns person/credential fields.
func queryHistory(ctx context.Context, c config, q queryParams, fetch func(context.Context, int64, int64, int, int) ([]record, error)) (map[string]any, error) {
	seen := map[string]bool{}
	newest := int64(0)
	for page := 1; page <= 100; page++ {
		rows, err := fetch(ctx, q.Start, q.End, page, 100)
		if err != nil {
			return nil, errors.New("upstream query failed")
		}
		if len(rows) > 100 {
			return nil, errors.New("upstream page invalid")
		}
		for _, r := range rows {
			at, err := r.At.Int64()
			var id string
			if json.Unmarshal(r.ID, &id) != nil {
				var n json.Number
				if json.Unmarshal(r.ID, &n) == nil {
					id = n.String()
				}
			}
			if err != nil || at < q.Start || at > q.End || id == "" || id == "null" || r.Channel == "" {
				return nil, errors.New("upstream record invalid")
			}
			if r.Channel != c.Channel {
				continue
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			if at > newest {
				newest = at
			}
		}
		if len(rows) < 100 {
			return map[string]any{"dss_history_query_count": len(seen), "dss_history_query_latest_at": newest, "dss_access_profile": "community-experimental"}, nil
		}
	}
	return nil, errors.New("query page limit exceeded")
}

type queryJob struct {
	Number, Message string
	Body            []byte
}
type cachedResponse struct {
	Raw  []byte
	Hash string
}

func response(err error) []byte {
	out := map[string]any{"result": 0, "message": "success", "ts": time.Now().Unix()}
	if err != nil {
		out["result"] = 1
		out["message"] = err.Error()
	}
	b, _ := json.Marshal(out)
	return b
}
func mqttSend(m mqtt.Client, topic string, body []byte) error {
	t := m.Publish(topic, 1, false, body)
	if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
		return errors.New("MQTT delivery not confirmed")
	}
	return nil
}
func queryExecute(ctx context.Context, info sdk.ConnectorInfo, p *sdk.PlatformClient, job queryJob, expected queryBinding, m mqtt.Client) (err error) {
	b, err := resolveQuery(ctx, p, job.Number)
	if err != nil {
		return err
	}
	q, err := decodeQuery(job.Body, b.Config, time.Now().Unix())
	if err != nil {
		return err
	}
	client := newClient(b.Config)
	payload, err := queryHistory(ctx, b.Config, q.Params, client.page)
	if err != nil {
		return err
	}
	fresh, err := resolveQuery(ctx, p, job.Number)
	if err != nil || !sameQueryBinding(b, fresh) {
		return errors.New("binding changed during query")
	}
	if !sameQueryBinding(b, expected) {
		return errors.New("subscription binding changed")
	}
	raw, _ := json.Marshal(payload)
	return mqttSend(m, "devices/telemetry", raw)
}

// Each bound device owns its long-lived subscription; no separate service
// MQTT credentials are required or accepted. The manager alone owns sessions.
func runQueryBridge(ctx context.Context, info sdk.ConnectorInfo, p *sdk.PlatformClient) {
	if os.Getenv("DSS_COMMANDS_ENABLED") != "true" {
		return
	}
	type session struct {
		Stamp  string
		Cancel context.CancelFunc
	}
	sessions := map[string]session{}
	stopAll := func() {
		for id, s := range sessions {
			s.Cancel()
			delete(sessions, id)
		}
	}
	defer stopAll()
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		accesses, err := snapshot(ctx, p)
		active := map[string]queryBinding{}
		numbers := map[string]int{}
		if err == nil {
			for _, a := range accesses {
				cfg, e := object(a["voucher"])
				if e != nil {
					continue
				}
				c, e := configuration(cfg)
				if e != nil {
					continue
				}
				stamp, _ := json.Marshal(cfg)
				ds, _ := a["devices"].([]any)
				for _, raw := range ds {
					d, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					v, e := object(d["voucher"])
					if e != nil {
						continue
					}
					id, number, token := str(d, "id"), str(d, "device_number"), str(v, "username")
					if id == "" || token == "" || !topicPart.MatchString(number) {
						continue
					}
					numbers[number]++
					active[id] = queryBinding{Config: c, ID: id, Number: number, Token: token, Stamp: string(stamp)}
				}
			}
		}
		for id, s := range sessions {
			b, ok := active[id]
			stamp := keyed([]byte("session"), b.Number, b.Token, b.Stamp)
			if !ok || numbers[b.Number] != 1 || stamp != s.Stamp {
				s.Cancel()
				delete(sessions, id)
			}
		}
		for id, b := range active {
			if numbers[b.Number] != 1 {
				continue
			}
			if _, ok := sessions[id]; ok {
				continue
			}
			child, cancel := context.WithCancel(ctx)
			sessions[id] = session{Stamp: keyed([]byte("session"), b.Number, b.Token, b.Stamp), Cancel: cancel}
			go runBoundQueries(child, info, p, b)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
func runBoundQueries(ctx context.Context, info sdk.ConnectorInfo, p *sdk.PlatformClient, binding queryBinding) {
	prefix := "plugin/" + info.ServiceIdentifier + "/devices/command/" + binding.Number + "/"
	jobs := make(chan queryJob, 32)
	opts := mqtt.NewClientOptions().AddBroker(info.MQTTBroker).SetClientID("dss-queries-" + keyed([]byte("instance"), info.InstanceID, binding.ID, binding.Token, binding.Stamp)[:24]).SetUsername(binding.Token).SetAutoReconnect(true).SetConnectTimeout(5 * time.Second)
	opts.SetDefaultPublishHandler(func(_ mqtt.Client, msg mqtt.Message) {
		id := strings.TrimPrefix(msg.Topic(), prefix)
		if !strings.HasPrefix(msg.Topic(), prefix) || !topicPart.MatchString(id) || msg.Retained() || len(msg.Payload()) > 4096 {
			return
		}
		job := queryJob{Number: binding.Number, Message: id, Body: append([]byte(nil), msg.Payload()...)}
		select {
		case jobs <- job:
		default:
		}
	})
	opts.SetOnConnectHandler(func(m mqtt.Client) {
		if ctx.Err() != nil {
			return
		}
		t := m.Subscribe(prefix+"+", 1, nil)
		t.WaitTimeout(5 * time.Second)
	})
	m := mqtt.NewClient(opts)
	defer m.Disconnect(250)
	for ctx.Err() == nil {
		t := m.Connect()
		if t.WaitTimeout(6*time.Second) && t.Error() == nil {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
	cache := map[string]cachedResponse{}
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-jobs:
			if ctx.Err() != nil {
				return
			}
			hash := keyed([]byte("query-request"), job.Number, string(job.Body))
			// Even cached replies require that this device still owns the subscription.
			fresh, err := resolveQuery(ctx, p, binding.Number)
			if err != nil || !sameQueryBinding(fresh, binding) {
				_ = mqttSend(m, "devices/command/response/"+job.Message, response(errors.New("binding or authorization unavailable")))
				continue
			}
			if old, ok := cache[job.Message]; ok {
				if old.Hash == hash {
					_ = mqttSend(m, "devices/command/response/"+job.Message, old.Raw)
				} else {
					_ = mqttSend(m, "devices/command/response/"+job.Message, response(errors.New("message_id already used")))
				}
				continue
			}
			if len(cache) >= 10000 {
				_ = mqttSend(m, "devices/command/response/"+job.Message, response(errors.New("command dedup capacity reached")))
				continue
			}
			commandCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			err = queryExecute(commandCtx, info, p, job, binding, m)
			cancel()
			raw := response(err)
			cache[job.Message] = cachedResponse{Raw: raw, Hash: hash}
			_ = mqttSend(m, "devices/command/response/"+job.Message, raw)
		}
	}
}
