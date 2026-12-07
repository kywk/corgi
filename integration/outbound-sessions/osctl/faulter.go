package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type faulter interface {
	Addr() string
	Down() error
	Up() error
	RejectUpgrade(status int) error
	ReadTimeout(d time.Duration) error
	Close()
}

var errNeedL7 = skipError{"toxiproxy 不檢視 HTTP，此情境需要內建 L7 proxy（-proxy-backend go）"}

type goFaulter struct{ p *faultProxy }

func (g goFaulter) Addr() string                      { return g.p.Addr() }
func (g goFaulter) Down() error                       { g.p.Down(); return nil }
func (g goFaulter) Up() error                         { g.p.Up(); return nil }
func (g goFaulter) RejectUpgrade(s int) error         { g.p.RejectUpgrade(s); return nil }
func (g goFaulter) ReadTimeout(d time.Duration) error { g.p.ReadTimeout(d); return nil }
func (g goFaulter) Close()                            { g.p.Close() }

// toxiFaulter 透過 toxiproxy 的 REST API 控制單一 proxy，只支援中斷與恢復。
type toxiFaulter struct {
	api    string
	name   string
	listen string
}

func newToxiFaulter(ctx context.Context, apiURL, listen, upstream string) (*toxiFaulter, error) {
	t := &toxiFaulter{api: trimURL(apiURL), name: "os12-gateway", listen: listen}
	body, _ := json.Marshal(object{"name": t.name, "listen": listen, "upstream": upstream, "enabled": true})
	if err := t.call(ctx, "POST", "/proxies", body); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *toxiFaulter) call(ctx context.Context, method, path string, body []byte) error {
	r, err := http.NewRequestWithContext(ctx, method, t.api+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("toxiproxy %s %s：HTTP %d", method, path, resp.StatusCode)
	}
	return nil
}

func (t *toxiFaulter) toggle(on bool) error {
	body, _ := json.Marshal(object{"enabled": on})
	return t.call(context.Background(), "POST", "/proxies/"+t.name, body)
}
func (t *toxiFaulter) Addr() string                    { return t.listen }
func (t *toxiFaulter) Down() error                     { return t.toggle(false) }
func (t *toxiFaulter) Up() error                       { return t.toggle(true) }
func (t *toxiFaulter) RejectUpgrade(int) error         { return errNeedL7 }
func (t *toxiFaulter) ReadTimeout(time.Duration) error { return errNeedL7 }
func (t *toxiFaulter) Close() {
	_ = t.call(context.Background(), "DELETE", "/proxies/"+t.name, nil)
}
