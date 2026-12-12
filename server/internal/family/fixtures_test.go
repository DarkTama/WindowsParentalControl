package family

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRPCFixturesParse(t *testing.T) {
	targets := map[string]func() any{
		"fam.snapshot":       func() any { return &SnapshotArgs{} },
		"fam.card.upsert":    func() any { return &CardUpsertArgs{} },
		"fam.session.create": func() any { return &SessionCreateArgs{} },
		"fam.unread":         func() any { return &UnreadArgs{} },
		"devices.list":       func() any { return &[]DeviceEntry{} },
	}
	files, _ := filepath.Glob("testdata/rpc/*.json")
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
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields() // a field in the file that the Go type lacks is a drift
		if err := dec.Decode(v); err != nil {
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
	// The reply of fam.session.create has its own shape; check it inline.
	var r SessionCreateReply
	if err := json.Unmarshal([]byte(`{"url":"https://pc.example.com/pc#T","expiresAt":1796000060}`), &r); err != nil || r.URL == "" {
		t.Fatal("reply shape")
	}
}
