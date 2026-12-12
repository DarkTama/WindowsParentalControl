package family

import (
	"context"
	"encoding/json"
	"testing"
)

func TestSettingsOpStoresFlagAndTemplate(t *testing.T) {
	fr := newFamRig(t)
	ctx := context.Background()
	if ChatEnabled(fr.db) {
		t.Fatal("chat must start off")
	}
	call := func(js string) error {
		_, err := fr.svc.handleSettingsOp(ctx, "pc", json.RawMessage(js))
		return err
	}
	if err := call(`{"chatEnabled":true,"dayoffTemplate":{"minutes":360,"start":"08:30","end":"21:00"}}`); err != nil {
		t.Fatal(err)
	}
	if !ChatEnabled(fr.db) {
		t.Fatal("flag not stored")
	}
	if got := fr.svc.dayOffTemplate(ctx); got.Minutes != 360 || got.Start != "08:30" || got.End != "21:00" {
		t.Fatalf("template %+v", got)
	}
	// A call without a field leaves that setting alone.
	if err := call(`{"dayoffTemplate":{"minutes":120,"start":"09:00","end":"20:00"}}`); err != nil {
		t.Fatal(err)
	}
	if !ChatEnabled(fr.db) {
		t.Fatal("flag was reset by a call that did not carry it")
	}
	// Bad values are refused and change nothing.
	for _, bad := range []string{`{"dayoffTemplate":{"minutes":0,"start":"09:00","end":"20:00"}}`,
		`{"dayoffTemplate":{"minutes":60,"start":"9","end":"20:00"}}`,
		`{"dayoffTemplate":{"minutes":60,"start":"20:00","end":"09:00"}}`, `not json`} {
		if err := call(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if got := fr.svc.dayOffTemplate(ctx); got.Minutes != 120 {
		t.Fatalf("a refused call changed the template: %+v", got)
	}
	if err := call(`{"chatEnabled":false}`); err != nil || ChatEnabled(fr.db) {
		t.Fatalf("turning chat off: %v", err)
	}
}
