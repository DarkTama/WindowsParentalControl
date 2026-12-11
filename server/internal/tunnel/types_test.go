package tunnel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFixturesRoundTrip(t *testing.T) {
	targets := map[string]func() any{
		"hello": func() any { return &Hello{} }, "welcome": func() any { return &Welcome{} },
		"req": func() any { return &Req{} }, "res": func() any { return &Res{} },
		"call": func() any { return &Call{} }, "reply": func() any { return &Reply{} },
		"queue": func() any { return &Queue{} }, "ack": func() any { return &Ack{} },
	}
	files, _ := filepath.Glob("testdata/protocol/*.json")
	if len(files) != len(targets) {
		t.Fatalf("found %d fixtures, want %d", len(files), len(targets))
	}
	for _, f := range files {
		name := filepath.Base(f[:len(f)-len(".json")])
		mk, ok := targets[name]
		if !ok {
			t.Fatalf("no type for fixture %s", f)
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		v := mk()
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var want, got any
		json.Unmarshal(raw, &want)
		json.Unmarshal(out, &got)
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("%s round trip differs:\nwant %s\ngot  %s", name, raw, out)
		}
	}
}

func TestReqFixtureIdentity(t *testing.T) {
	raw, _ := os.ReadFile("testdata/protocol/req.json")
	var r Req
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if r.Identity.Role != RoleChild || r.Identity.ChildSid != "S-1-5-21-1-2-3-1001" || r.Identity.DeviceID != "d1" || string(r.Body) != `{"minutes":15}` {
		t.Fatalf("%+v", r)
	}
}
