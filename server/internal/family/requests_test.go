package family

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRequestsHistoryForChildAndAdmin(t *testing.T) {
	fr, adm, a, b := readyFam(t)
	ctx := context.Background()
	for _, args := range []CardUpsertArgs{
		{RefKind: "grace", RefID: "r1", ChildSid: sidA, Kind: "extra_time", State: "approved", Payload: map[string]any{"minutes": 15}},
		{RefKind: "grace", RefID: "r2", ChildSid: sidA, Kind: "day_off", State: "queued", Payload: map[string]any{"reason": "sakit"}},
		{RefKind: "grace", RefID: "r3", ChildSid: sidB, Kind: "extra_time", State: "pending", Payload: map[string]any{"minutes": 30}},
		{RefKind: "grace", RefID: "r4", ChildSid: sidB, Kind: "extra_time", State: "declined", Payload: map[string]any{"minutes": 5}},
	} {
		if _, err := fr.svc.upsertCard(ctx, args); err != nil {
			t.Fatal(err)
		}
	}
	type resp struct {
		Requests []RequestView `json:"requests"`
	}
	get := func(c cred) resp {
		w := fr.do(c, "GET", "/api/fam/requests", "")
		if w.Code != 200 {
			t.Fatalf("requests: %d %s", w.Code, w.Body)
		}
		var out resp
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// A child sees their own asks only, every state, newest first; a queued one is listed.
	ra := get(a)
	if len(ra.Requests) != 2 || ra.Requests[0].State != "queued" || ra.Requests[1].State != "approved" {
		t.Fatalf("child A: %+v", ra.Requests)
	}
	rb := get(b)
	if len(rb.Requests) != 2 {
		t.Fatalf("child B: %+v", rb.Requests)
	}
	for _, r := range rb.Requests {
		if r.Kind == "day_off" {
			t.Fatalf("child B sees A's ask: %+v", r)
		}
	}

	// The admin sees what is still waiting (pending and queued), with the child's name.
	ad := get(adm)
	if len(ad.Requests) != 2 {
		t.Fatalf("admin: %+v", ad.Requests)
	}
	for _, r := range ad.Requests {
		if r.State != "pending" && r.State != "queued" || r.ChildName == "" {
			t.Fatalf("admin line: %+v", r)
		}
	}

	if w := fr.do(cred{}, "GET", "/api/fam/requests", ""); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
}

func TestAdminCardPushOpensTheKeluargaTab(t *testing.T) {
	fr, _, _, _ := readyFam(t)
	if _, err := fr.svc.upsertCard(context.Background(), CardUpsertArgs{
		RefKind: "grace", RefID: "r9", ChildSid: sidA, Kind: "extra_time", State: "pending", Payload: map[string]any{"minutes": 10},
	}); err != nil {
		t.Fatal(err)
	}
	fr.pusher.mu.Lock()
	defer fr.pusher.mu.Unlock()
	if len(fr.pusher.sent) == 0 || fr.pusher.sent[len(fr.pusher.sent)-1].msg.URL != "/?tab=fam" {
		t.Fatalf("push: %+v", fr.pusher.sent)
	}
}
