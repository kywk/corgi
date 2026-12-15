package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestAccessClients(t *testing.T) {
	const item = `"accessClient":"ac_demo","name":"demo","enabled":false,"grants":[{"projectId":"p","enabled":true,"actions":["requestAgent","registerSkill","registerHarness"],"targets":[],"createSubproject":false}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/admin/workspaces/w/access-clients":
			w.Write([]byte(`{"items":[{` + item + `}],"revision":3}`))
		case "PUT /v1/admin/workspaces/w/access-clients/ac_demo":
			var got, want map[string]any
			json.Unmarshal([]byte(`{`+item+`,"revision":3}`), &want)
			delete(want, "accessClient")
			if json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("body %v", got)
			}
			w.Write([]byte(`{` + item + `,"revision":4}`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	page, err := c.ListAccessClients(ctx, "w")
	if err != nil || len(page.Items) != 1 {
		t.Fatal(page, err)
	}
	a := page.Items[0]
	if !reflect.DeepEqual(a.Grants[0].Actions, []string{ActionRequestAgent, ActionRegisterSkill, ActionRegisterHarness}) {
		t.Fatal(a)
	}
	out, err := c.PutAccessClient(ctx, "w", a.AccessClient, PutAccessClientRequest{Name: a.Name, Enabled: a.Enabled, Grants: a.Grants, Revision: page.Revision})
	a.Revision = 4
	if err != nil || !reflect.DeepEqual(out, &a) {
		t.Fatal(out, err)
	}
	if _, err = c.PutAccessClient(ctx, "w", "../other", PutAccessClientRequest{}); err == nil {
		t.Fatal("unsafe path")
	}
}

func TestOptionalAccessClient(t *testing.T) {
	for _, v := range []any{&CreateKeyRequest{}, &KeyRequest{}, &Key{}, &Consumer{}, &PutConsumerRequest{}} {
		for _, raw := range []string{`{}`, `{"accessClient":"ac_demo"}`} {
			if err := json.Unmarshal([]byte(raw), v); err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(v)
			var fields map[string]any
			if err != nil || json.Unmarshal(b, &fields) != nil {
				t.Fatal(err)
			}
			id, ok := fields["accessClient"]
			if ok != (raw != "{}") || ok && id != "ac_demo" {
				t.Fatalf("%T %v", v, id)
			}
		}
	}
}
