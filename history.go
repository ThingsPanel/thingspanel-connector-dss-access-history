// SPDX-License-Identifier: MIT
// Copyright (c) 2026 ThingsPanel contributors
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const historyPath = "/obms/api/v1.1/acs/access/record/fetch/page"
const authPath = "/brms/api/v1.0/accounts/authorize"

type config struct {
	Base, User, Password, Channel, Build string
	Product, Profile                     string
	Start                                int64
}

func str(m map[string]any, k string) string { v, _ := m[k].(string); return strings.TrimSpace(v) }
func configuration(m map[string]any) (config, error) {
	c := config{Product: str(m, "dss_product"), Profile: str(m, "api_profile"), Base: strings.TrimRight(str(m, "base_url"), "/"), User: str(m, "username"), Password: str(m, "password"), Channel: str(m, "channel_id"), Build: str(m, "dss_build")}
	if c.Profile == "" {
		c.Profile = "community-history-v1"
	}
	if c.Profile != "community-history-v1" {
		return c, errors.New("unsupported DSS API profile")
	}
	u, e := url.Parse(c.Base)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return c, errors.New("HTTPS origin required")
	}
	c.Start, e = strconv.ParseInt(str(m, "start_unix"), 10, 64)
	if e != nil || c.Start <= 0 || c.User == "" || c.Password == "" || c.Channel == "" || c.Build == "" {
		return c, errors.New("build, credentials, channel and positive start_unix required")
	}
	return c, nil
}

type client struct {
	cfg   config
	http  *http.Client
	token string
}

func newClient(c config) *client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if file := os.Getenv("DSS_CA_FILE"); file != "" {
		roots, _ := x509.SystemCertPool()
		if roots == nil {
			roots = x509.NewCertPool()
		}
		b, err := os.ReadFile(file)
		if err != nil || !roots.AppendCertsFromPEM(b) {
			roots = x509.NewCertPool()
		}
		transport.TLSClientConfig.RootCAs = roots
	}
	return &client{cfg: c, http: &http.Client{Timeout: 15 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *client) request(ctx context.Context, path string, payload any) (int, map[string]json.RawMessage, error) {
	b, _ := json.Marshal(payload)
	req, e := http.NewRequestWithContext(ctx, "POST", c.cfg.Base+path, bytes.NewReader(b))
	if e != nil {
		return 0, nil, errors.New("request invalid")
	}
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("Accept-Language", "en")
	if c.token != "" {
		req.Header.Set("X-Subject-Token", c.token)
	}
	r, e := c.http.Do(req)
	if e != nil {
		return 0, nil, errors.New("DSS transport failed")
	}
	defer r.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(r.Body, (4<<20)+1))
	if e != nil || len(raw) > 4<<20 {
		return r.StatusCode, nil, errors.New("DSS response exceeds limit or read failed")
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return r.StatusCode, nil, errors.New("DSS JSON invalid")
	}
	return r.StatusCode, m, nil
}
func text(m map[string]json.RawMessage, k string) string {
	var s string
	_ = json.Unmarshal(m[k], &s)
	return s
}
func digest(s string) string { h := md5.Sum([]byte(s)); return hex.EncodeToString(h[:]) }
func (c *client) login(ctx context.Context) error {
	c.token = ""
	status, m, e := c.request(ctx, authPath, map[string]string{"userName": c.cfg.User, "clientType": "WINPC_V2"})
	if e != nil {
		return e
	}
	realm, nonce := text(m, "realm"), text(m, "randomKey")
	if status != 401 || realm == "" || nonce == "" {
		return errors.New("unrecognized DSS challenge")
	}
	signature := digest(digest(c.cfg.User+":"+realm+":"+digest(digest(c.cfg.User+digest(c.cfg.Password)))) + ":" + nonce)
	status, m, e = c.request(ctx, authPath, map[string]string{"userName": c.cfg.User, "clientType": "WINPC_V2", "randomKey": nonce, "signature": signature})
	if e != nil {
		return e
	}
	if code, exists := m["code"]; exists {
		var n int
		if json.Unmarshal(code, &n) != nil || n != 1000 {
			return errors.New("DSS login business response rejected")
		}
	}
	if status != 200 || text(m, "token") == "" {
		return errors.New("DSS login denied")
	}
	c.token = text(m, "token")
	return nil
}

type record struct {
	ID      json.RawMessage `json:"id"`
	At      json.Number     `json:"alarmTime"`
	Channel string          `json:"channelId"`
}

func (c *client) page(ctx context.Context, start, end int64, page, size int) ([]record, error) {
	if start <= 0 || end < start || page < 1 || page > 1000 || size < 1 || size > 1000 {
		return nil, errors.New("invalid DSS Unix-second window or pagination")
	}
	if c.token == "" {
		if e := c.login(ctx); e != nil {
			return nil, e
		}
	}
	body := map[string]string{"page": strconv.Itoa(page), "pageSize": strconv.Itoa(size), "startTime": strconv.FormatInt(start, 10), "endTime": strconv.FormatInt(end, 10)}
	status, m, e := c.request(ctx, historyPath, body)
	if e != nil {
		return nil, e
	}
	if status == 401 {
		if e = c.login(ctx); e != nil {
			return nil, e
		}
		status, m, e = c.request(ctx, historyPath, body)
		if e != nil {
			return nil, e
		}
	}
	if status != 200 {
		return nil, fmt.Errorf("DSS history HTTP %d", status)
	}
	var code int
	if json.Unmarshal(m["code"], &code) != nil || code != 1000 {
		return nil, errors.New("DSS success code unrecognized")
	}
	var data struct {
		Rows []record `json:"pageData"`
	}
	if json.Unmarshal(m["data"], &data) != nil || data.Rows == nil {
		return nil, errors.New("DSS pageData missing")
	}
	for _, row := range data.Rows {
		at, err := row.At.Int64()
		if err != nil || at < start || at > end {
			return nil, errors.New("DSS alarmTime outside requested Unix-second window; profile mismatch")
		}
	}
	return data.Rows, nil
}

type checkpoint struct {
	Cursor int64            `json:"cursor"`
	Seen   map[string]int64 `json:"seen"`
}
type engine struct {
	File               string
	Key                []byte
	Scope              string
	State              checkpoint
	PageSize, MaxPages int
}

func keyed(key []byte, parts ...string) string {
	b, _ := json.Marshal(parts)
	h := hmac.New(sha256.New, key)
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}
func (e *engine) load() error {
	if len(e.Key) < 32 {
		return errors.New("DSS_PRIVACY_KEY requires at least 32 bytes")
	}
	e.State = checkpoint{Seen: map[string]int64{}}
	if e.File == ":memory:" {
		return nil
	}
	b, err := os.ReadFile(e.File)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errors.New("checkpoint unreadable")
	}
	if json.Unmarshal(b, &e.State) != nil || e.State.Seen == nil || e.State.Cursor < 0 || len(e.State.Seen) > 100000 {
		return errors.New("checkpoint invalid")
	}
	return nil
}
func (e *engine) save() error {
	if e.File == ":memory:" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(e.File), 0700); err != nil {
		return err
	}
	b, _ := json.Marshal(e.State)
	f, err := os.CreateTemp(filepath.Dir(e.File), ".checkpoint-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, e.File); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(e.File))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// Fixed closed windows and overlap give at-least-once recovery; late arrivals
// older than overlap need an explicit replay with an earlier start/config.
func (e *engine) poll(ctx context.Context, c config, now int64, fetch func(context.Context, int64, int64, int, int) ([]record, error), emit func(map[string]any) error) error {
	start := e.State.Cursor - 300
	if start < c.Start {
		start = c.Start
	}
	if now < start {
		return errors.New("clock before cursor")
	}
	end := now - 5
	if end < start {
		return nil
	}
	if end > start+3600 {
		end = start + 3600
	}
	size, max := e.PageSize, e.MaxPages
	if size <= 0 {
		size = 100
	}
	if max <= 0 {
		max = 1000
	}
	for p := 1; p <= max; p++ {
		rows, err := fetch(ctx, start, end, p, size)
		if err != nil {
			return err
		}
		if len(rows) > size {
			return errors.New("oversized page")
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
			if err != nil || at < start || at > end || id == "" || id == "null" || r.Channel == "" {
				return errors.New("record identity/time invalid")
			}
			if r.Channel != c.Channel {
				continue
			}
			key := keyed(e.Key, e.Scope, r.Channel, id)
			if _, ok := e.State.Seen[key]; ok {
				continue
			}
			if len(e.State.Seen) >= 100000 {
				return errors.New("dedup capacity reached")
			}
			if err = emit(map[string]any{"dss_access_event_key": key, "dss_access_at": at, "dss_access_profile": "community-experimental"}); err != nil {
				return err
			}
			e.State.Seen[key] = at
			if err = e.save(); err != nil {
				delete(e.State.Seen, key)
				return err
			}
		}
		if len(rows) < size {
			old := e.State.Cursor
			e.State.Cursor = end
			for k, t := range e.State.Seen {
				if t < end-600 {
					delete(e.State.Seen, k)
				}
			}
			if err = e.save(); err != nil {
				e.State.Cursor = old
				return err
			}
			return nil
		}
	}
	return errors.New("page limit reached; cursor not advanced")
}

// Only the single collection worker owns this store. It never contains raw IDs
// or credentials. Scope changes start fresh; unbound scopes are dropped.
type memoryStore struct{ states map[string]*engine }

func (m *memoryStore) obtain(scope, root string, key []byte) (*engine, error) {
	if root == ":memory:" {
		if m.states == nil {
			m.states = map[string]*engine{}
		}
		if e := m.states[scope]; e != nil {
			return e, nil
		}
	}
	file := root
	if root != ":memory:" {
		file = filepath.Join(root, scope+".json")
	}
	e := &engine{File: file, Key: key, Scope: scope}
	if err := e.load(); err != nil {
		return nil, err
	}
	if root == ":memory:" {
		m.states[scope] = e
	}
	return e, nil
}
func (m *memoryStore) prune(active map[string]bool) {
	for scope := range m.states {
		if !active[scope] {
			delete(m.states, scope)
		}
	}
}
