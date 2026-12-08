package seed_test

import (
	"context"
	"testing"

	"bdui-core/internal/seed"
	"bdui-core/internal/testutil"
)

func TestDefaultScreensAreComplete(t *testing.T) {
	screens, err := seed.DefaultScreens()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"main_menu": false, "bookmark_card": false, "search_results": false, "tag_filter": false}
	for _, s := range screens {
		if _, ok := want[s.Name]; !ok {
			t.Errorf("unexpected screen %s", s.Name)
		}
		want[s.Name] = true
		if s.Status != "published" || s.Version != 1 || len(s.Layout.Blocks) == 0 {
			t.Errorf("%s malformed: %+v", s.Name, s)
		}
	}
	for n, ok := range want {
		if !ok {
			t.Errorf("missing screen %s", n)
		}
	}
}

func TestSeedIsIdempotentAndNeverOverwrites(t *testing.T) {
	st := &testutil.FakeScreens{}
	ctx := context.Background()
	if err := seed.Screens(ctx, st); err != nil {
		t.Fatal(err)
	}
	st.Docs[0].Description = "edited by admin"
	if err := seed.Screens(ctx, st); err != nil {
		t.Fatal(err)
	}
	if len(st.Docs) != 4 || st.Docs[0].Description != "edited by admin" {
		t.Errorf("seed must be insert-if-absent; docs=%d desc=%q", len(st.Docs), st.Docs[0].Description)
	}
}
