package bdui_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"bdui-core/internal/bdui"
	"bdui-core/internal/model"
	"bdui-core/internal/seed"
	"bdui-core/internal/testutil"
)

func setup(t *testing.T) (*bdui.Renderer, *testutil.FakeData, *testutil.FakeScreens) {
	t.Helper()
	screens := &testutil.FakeScreens{}
	if err := seed.Screens(context.Background(), screens); err != nil {
		t.Fatal(err)
	}
	data := testutil.NewFakeData()
	return bdui.New(screens, data), data, screens
}

func ids(rs model.RenderedScreen) []string {
	var out []string
	for _, c := range rs.Components {
		out = append(out, c.ID)
	}
	return out
}

func indexOf(xs []string, v string) int {
	for i, x := range xs {
		if x == v {
			return i
		}
	}
	return -1
}

func render(t *testing.T, r *bdui.Renderer, name string, uid int64, params map[string]string) *bdui.Result {
	t.Helper()
	res, err := r.Render(context.Background(), name, bdui.Request{TelegramID: uid, FirstName: "Ann", Params: params})
	if err != nil {
		t.Fatalf("render %s: %v", name, err)
	}
	return res
}

func TestMainMenuEmptyUser(t *testing.T) {
	r, _, _ := setup(t)
	res := render(t, r, "main_menu", 1, nil)
	got := ids(res.Screen)
	if indexOf(got, "empty_hint") < 0 {
		t.Errorf("empty user should see hint, got %v", got)
	}
	for _, unwanted := range []string{"recent_list", "unread_list", "notes_list"} {
		if indexOf(got, unwanted) >= 0 {
			t.Errorf("%s must be hidden for empty user", unwanted)
		}
	}
	if !strings.Contains(res.Screen.Components[0].Text, "Hi Ann!") || !strings.Contains(res.Screen.Components[0].Text, "<b>0</b>") {
		t.Errorf("template not expanded: %q", res.Screen.Components[0].Text)
	}
	if res.Screen.Variant != "default" || res.Screen.Version != 1 || res.Screen.ParseMode != "HTML" {
		t.Errorf("unexpected envelope: %+v", res.Screen)
	}
}

func TestBoostUnreadForReaders(t *testing.T) {
	r, d, _ := setup(t)
	u, _ := d.UpsertUser(context.Background(), 1, "", "Ann")
	for i := 0; i < 4; i++ {
		d.Add(u.ID, model.Bookmark{Kind: "link", Title: "Article", IsRead: false})
	}
	d.Add(u.ID, model.Bookmark{Kind: "note", Title: "n", IsRead: true})
	res := render(t, r, "main_menu", 1, nil)
	got := ids(res.Screen)
	if res.Screen.Meta.TopInterest != "unread" {
		t.Fatalf("interest = %q", res.Screen.Meta.TopInterest)
	}
	if !(indexOf(got, "unread_list") > 0 && indexOf(got, "unread_list") < indexOf(got, "notes_list")) {
		t.Errorf("unread block must come before notes block: %v", got)
	}
	if got[0] != "header" {
		t.Errorf("pinned header must stay first: %v", got)
	}
}

func TestBoostNotesForNoteTakers(t *testing.T) {
	r, d, _ := setup(t)
	u, _ := d.UpsertUser(context.Background(), 2, "", "Bob")
	d.Add(u.ID, model.Bookmark{Kind: "link", Title: "Article"})
	for i := 0; i < 3; i++ {
		d.Add(u.ID, model.Bookmark{Kind: "audio", Title: "memo", IsRead: true})
	}
	res := render(t, r, "main_menu", 2, nil)
	got := ids(res.Screen)
	if res.Screen.Meta.TopInterest != "audio_notes" {
		t.Fatalf("interest = %q", res.Screen.Meta.TopInterest)
	}
	if indexOf(got, "notes_list") > indexOf(got, "unread_list") || indexOf(got, "notes_list") < 0 {
		t.Errorf("notes block must be promoted: %v", got)
	}
	if len(res.Screen.Meta.Boosted) != 1 || res.Screen.Meta.Boosted[0] != "notes_block" {
		t.Errorf("boosted = %v", res.Screen.Meta.Boosted)
	}
}

func TestUserValuesAreHTMLEscaped(t *testing.T) {
	r, d, _ := setup(t)
	u, _ := d.UpsertUser(context.Background(), 3, "", "Eve")
	id := d.Add(u.ID, model.Bookmark{Kind: "link", Title: "<script>alert(1)</script>", URL: "https://x.test/a", Domain: "x.test"})
	res := render(t, r, "bookmark_card", 3, map[string]string{"bookmark_id": itoa(id)})
	text := res.Screen.Components[0].Text
	if strings.Contains(text, "<script>") || !strings.Contains(text, "&lt;script&gt;") {
		t.Errorf("title not escaped: %q", text)
	}
	if !strings.Contains(text, "<b>") {
		t.Errorf("admin-authored markup must survive: %q", text)
	}
}

func TestBookmarkCardButtonsFollowState(t *testing.T) {
	r, d, _ := setup(t)
	u, _ := d.UpsertUser(context.Background(), 4, "", "Dan")
	id := d.Add(u.ID, model.Bookmark{Kind: "link", Title: "T", URL: "https://x.test/a"})
	btn := func() map[string]model.RenderedButton {
		res := render(t, r, "bookmark_card", 4, map[string]string{"bookmark_id": itoa(id)})
		m := map[string]model.RenderedButton{}
		for _, c := range res.Screen.Components {
			for _, b := range c.Buttons {
				m[b.ID] = b
			}
		}
		return m
	}
	b := btn()
	if _, ok := b["btn_mark_read"]; !ok {
		t.Error("unread bookmark needs Mark read")
	}
	if _, ok := b["btn_mark_unread"]; ok {
		t.Error("unread bookmark must not show Mark unread")
	}
	if b["btn_open"].Action == nil || b["btn_open"].Action.URL != "https://x.test/a" {
		t.Errorf("open action: %+v", b["btn_open"].Action)
	}
	if got := b["btn_mark_read"].Action.Params["bookmark_id"]; got != itoa(id) {
		t.Errorf("callback params not expanded: %q", got)
	}
	_ = d.SetRead(context.Background(), u.ID, id, true)
	b = btn()
	if _, ok := b["btn_mark_unread"]; !ok {
		t.Error("read bookmark needs Mark unread")
	}
}

func TestSearchRecordsSearchEventAndImpressions(t *testing.T) {
	r, d, _ := setup(t)
	u, _ := d.UpsertUser(context.Background(), 5, "", "Sam")
	d.Add(u.ID, model.Bookmark{Kind: "link", Title: "Postgres indexing guide"})
	d.Add(u.ID, model.Bookmark{Kind: "link", Title: "Cooking pasta"})
	res := render(t, r, "search_results", 5, map[string]string{"q": "postgres"})
	var search []model.Event
	imps := 0
	for _, e := range res.Events {
		switch e.EventType {
		case "search":
			search = append(search, e)
		case "impression":
			imps++
		}
	}
	if len(search) != 1 || search[0].Meta["results"] != 1 || search[0].Meta["query"] != "postgres" {
		t.Fatalf("search events = %+v", search)
	}
	if imps < 3 { // 1 результат + 2 статические кнопки
		t.Errorf("impressions = %d", imps)
	}
}

func TestSearchNoResultsShowsEmptyText(t *testing.T) {
	r, _, _ := setup(t)
	res := render(t, r, "search_results", 6, map[string]string{"q": "nothing"})
	if indexOf(ids(res.Screen), "results_empty") < 0 {
		t.Errorf("expected empty text: %v", ids(res.Screen))
	}
}

func TestTagFilterBuildsNavigateActions(t *testing.T) {
	r, d, _ := setup(t)
	u, _ := d.UpsertUser(context.Background(), 7, "", "Tim")
	d.Add(u.ID, model.Bookmark{Kind: "link", Title: "a", Tags: []string{"go", "db"}})
	d.Add(u.ID, model.Bookmark{Kind: "link", Title: "b", Tags: []string{"go"}})
	res := render(t, r, "tag_filter", 7, nil)
	var tags model.Component
	for _, c := range res.Screen.Components {
		if c.ID == "tags" {
			tags = c
		}
	}
	if len(tags.Buttons) != 2 || tags.Columns != 2 {
		t.Fatalf("tags component: %+v", tags)
	}
	b := tags.Buttons[0]
	if b.Text != "#go (2)" || b.Action.Screen != "search_results" || b.Action.Params["tag"] != "go" {
		t.Errorf("tag button: %+v %+v", b, b.Action)
	}
}

func TestVariantSelection(t *testing.T) {
	r, _, screens := setup(t)
	screens.Docs = append(screens.Docs, &model.Screen{Name: "main_menu", Variant: "B", Version: 1, Status: "published",
		Layout: model.Layout{Blocks: []model.Block{{ID: "only_b", Type: "text", Text: "variant B"}}}})
	even := render(t, r, "main_menu", 2, nil) // 2 % 2 == 0 -> "B" имеет индекс 1 в [default,B]; 2%2=0 -> default
	odd := render(t, r, "main_menu", 3, nil)
	if even.Screen.Variant != "default" || odd.Screen.Variant != "B" {
		t.Errorf("bucketing: even=%s odd=%s", even.Screen.Variant, odd.Screen.Variant)
	}
	res, err := r.Render(context.Background(), "main_menu", bdui.Request{TelegramID: 2, Variant: "B"})
	if err != nil || res.Screen.Variant != "B" || ids(res.Screen)[0] != "only_b" {
		t.Errorf("forced variant: %v %+v", err, res)
	}
}

func TestLatestPublishedVersionWinsAndDraftIgnored(t *testing.T) {
	r, _, screens := setup(t)
	mk := func(v int, status, text string) *model.Screen {
		return &model.Screen{Name: "main_menu", Variant: "default", Version: v, Status: status,
			Layout: model.Layout{Blocks: []model.Block{{ID: "h", Type: "text", Text: text}}}}
	}
	screens.Docs = append(screens.Docs, mk(2, "published", "v2"), mk(3, "draft", "v3-draft"))
	res := render(t, r, "main_menu", 1, nil)
	if res.Screen.Version != 2 || res.Screen.Components[0].Text != "v2" {
		t.Errorf("got v%d %q", res.Screen.Version, res.Screen.Components[0].Text)
	}
}

func TestErrors(t *testing.T) {
	r, d, _ := setup(t)
	if _, err := r.Render(context.Background(), "nope", bdui.Request{TelegramID: 1}); !errors.Is(err, bdui.ErrScreenNotFound) {
		t.Errorf("want ErrScreenNotFound, got %v", err)
	}
	other, _ := d.UpsertUser(context.Background(), 9, "", "O")
	id := d.Add(other.ID, model.Bookmark{Kind: "note", Title: "private"})
	_, err := r.Render(context.Background(), "bookmark_card", bdui.Request{TelegramID: 8, Params: map[string]string{"bookmark_id": itoa(id)}})
	if !errors.Is(err, bdui.ErrBookmarkNotFound) {
		t.Errorf("users must not read each other's bookmarks, got %v", err)
	}
}

func TestUnknownBlockTypeIsAnError(t *testing.T) {
	r, _, screens := setup(t)
	screens.Docs = append(screens.Docs, &model.Screen{Name: "broken", Variant: "default", Version: 1, Status: "published",
		Layout: model.Layout{Blocks: []model.Block{{ID: "x", Type: "carousel"}}}})
	if _, err := r.Render(context.Background(), "broken", bdui.Request{TelegramID: 1}); err == nil {
		t.Error("expected error for unknown block type")
	}
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }
