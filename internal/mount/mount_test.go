package mount

import (
	"encoding/json"
	"testing"
)

func roundTrip(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMetadata(t *testing.T) {
	const digest = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	r := Resource{Kind: "skill", Ref: Ref{"res_1", 3}, Slug: "greet", Name: "Greet", SHA256: digest, ContentFormat: "text/plain", Text: "hello", RequiredTools: []string{}}
	original := map[string]any{"other": "kept"}
	meta := roundTrip(t, Attach(original, []Resource{r}))
	if len(original) != 1 || meta["other"] != "kept" {
		t.Fatalf("metadata = %v, original = %v", meta, original)
	}
	got, err := Resources(meta)
	if err != nil || len(got) != 1 || got[0].Text != "hello" || got[0].Ref != r.Ref {
		t.Fatalf("resources = %+v, %v", got, err)
	}
	loaded := Confirmed(roundTrip(t, Report(nil, Loading(got))))
	if len(loaded) != 1 || loaded[0] != (Loaded{r.Ref, digest}) {
		t.Fatalf("loaded = %+v", loaded)
	}

	r.Text = "changed"
	if _, err := Resources(roundTrip(t, Attach(nil, []Resource{r}))); err != ErrInvalid {
		t.Errorf("accepted text that does not match its digest: %v", err)
	}
	if got, err := Resources(nil); got != nil || err != nil {
		t.Errorf("no metadata = %v, %v", got, err)
	}
	if meta := Attach(nil, nil); meta != nil {
		t.Errorf("metadata without resources = %v", meta)
	}
	for _, bad := range []any{"text", map[string]any{"loaded": "x"}, map[string]any{"loaded": make([]any, MaxItems+1)}} {
		if got := Confirmed(map[string]any{URI: bad}); got != nil {
			t.Errorf("%v was read as %v", bad, got)
		}
	}
}

func TestSupported(t *testing.T) {
	for card, want := range map[string]bool{
		`{"capabilities":{"extensions":[{"uri":"other"},{"uri":"` + URI + `"}]}}`: true,
		`{"capabilities":{"extensions":[{"uri":"other"}]}}`:                       false,
		`{}`: false, ``: false,
	} {
		if Supported(json.RawMessage(card)) != want {
			t.Errorf("%s: want %v", card, want)
		}
	}
}
