package bot_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"bdui-core/internal/api"
	"bdui-core/internal/bdui"
	"bdui-core/internal/bot"
	"bdui-core/internal/enrich"
	"bdui-core/internal/model"
	"bdui-core/internal/seed"
	"bdui-core/internal/service"
	"bdui-core/internal/testutil"
)

var ann = service.TGUser{ID: 1, FirstName: "Ann"}

// newCore связывает bot -> настоящий HTTP API BDUI (httptest) -> рендерер -> заглушки: весь путь тонкого клиента.
func newCore(t *testing.T) (*bot.Core, *testutil.FakeData, *testutil.FakeScreens) {
	t.Helper()
	screens := &testutil.FakeScreens{}
	_ = seed.Screens(context.Background(), screens)
	data := testutil.NewFakeData()
	enr := &testutil.FakeEnricher{Res: &enrich.Result{Title: "Go 1.22", Domain: "go.dev", Tags: []string{"golang"}}}
	svc := &service.Service{Data: data, Enricher: enr}
	srv := httptest.NewServer((&api.Server{Renderer: bdui.New(screens, data), Svc: svc}).Engine())
	t.Cleanup(srv.Close)
	return bot.NewCore(bot.NewHTTPClient(srv.URL), svc), data, screens
}

func findButton(v bot.View, text string) (bot.KButton, bool) {
	for _, row := range v.Keyboard {
		for _, b := range row {
			if strings.Contains(b.Text, text) {
				return b, true
			}
		}
	}
	return bot.KButton{}, false
}

func TestToViewLayoutsGridAndURLButtons(t *testing.T) {
	rs := &model.RenderedScreen{Screen: "s", Version: 3, Variant: "B", ParseMode: "HTML", Components: []model.Component{
		{ID: "t1", Type: "text", Text: "Hello"},
		{ID: "t2", Type: "text", Text: "World"},
		{ID: "g", Type: "button_grid", Columns: 2, Buttons: []model.RenderedButton{
			{ID: "a", Text: "A", Action: &model.Action{Type: "navigate", Screen: "x"}},
			{ID: "b", Text: "B", Action: &model.Action{Type: "url", URL: "https://e.test"}},
			{ID: "c", Text: "C", Action: &model.Action{Type: "navigate", Screen: "y"}},
		}},
	}}
	tk := bot.NewTokens(10)
	v := bot.ToView(rs, tk)
	if v.Text != "Hello\nWorld" || len(v.Keyboard) != 2 || len(v.Keyboard[0]) != 2 || len(v.Keyboard[1]) != 1 {
		t.Fatalf("view: %+v", v)
	}
	if v.Keyboard[0][1].URL != "https://e.test" || v.Keyboard[0][1].Data != "" {
		t.Errorf("url button: %+v", v.Keyboard[0][1])
	}
	ref, ok := tk.Get(v.Keyboard[0][0].Data)
	if !ok || ref.ButtonID != "a" || ref.Version != 3 || ref.Variant != "B" {
		t.Errorf("token ref: %+v", ref)
	}
	if len(v.Keyboard[0][0].Data) > 64 {
		t.Error("callback_data must fit Telegram's 64-byte limit")
	}
}

func TestTokensEvictOldest(t *testing.T) {
	tk := bot.NewTokens(2)
	a := tk.Put(bot.ActionRef{ButtonID: "a"})
	tk.Put(bot.ActionRef{ButtonID: "b"})
	tk.Put(bot.ActionRef{ButtonID: "c"})
	if _, ok := tk.Get(a); ok {
		t.Error("oldest token should be evicted")
	}
}

func TestStartRendersMenuFromBDUI(t *testing.T) {
	c, _, screens := newCore(t)
	v, err := c.OnText(context.Background(), ann, "/start")
	if err != nil || !strings.Contains(v.Text, "Hi Ann!") {
		t.Fatalf("%v %q", err, v.Text)
	}
	if _, ok := findButton(v, "Search"); !ok {
		t.Fatal("search button missing")
	}
	// Меняем экран в «MongoDB»: интерфейс бота меняется без изменения или перезапуска бота.
	for _, s := range screens.Docs {
		if s.Name == "main_menu" {
			s.Layout.Blocks[0].Text = "🚀 New header for {{user.first_name}}"
		}
	}
	v, _ = c.OnText(context.Background(), ann, "/menu")
	if !strings.HasPrefix(v.Text, "🚀 New header for Ann") {
		t.Errorf("config change not reflected: %q", v.Text)
	}
}

func TestSaveLinkShowsCardAndButtonsWork(t *testing.T) {
	c, data, _ := newCore(t)
	ctx := context.Background()
	v, err := c.OnText(ctx, ann, "https://go.dev/blog/go1.22")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v.Text, "✅ Saved!") || !strings.Contains(v.Text, "Go 1.22") || !strings.Contains(v.Text, "#golang") {
		t.Fatalf("card: %q", v.Text)
	}
	if _, ok := findButton(v, "Open"); !ok {
		t.Error("link card needs an Open url button")
	}
	mark, ok := findButton(v, "Mark read")
	if !ok {
		t.Fatal("no Mark read button")
	}
	res, err := c.OnCallback(ctx, ann, mark.Data)
	if err != nil || res.View == nil {
		t.Fatalf("%v %+v", err, res)
	}
	if st, _ := data.Stats(ctx, 10); st.Unread != 0 {
		t.Errorf("bookmark should be read, stats %+v", st)
	}
	if _, ok := findButton(*res.View, "Mark unread"); !ok {
		t.Error("card should now offer Mark unread")
	}
	if clicks := data.EventsOfType("click"); len(clicks) != 1 || clicks[0].ButtonID != "btn_mark_read" || clicks[0].Screen != "bookmark_card" {
		t.Errorf("click analytics: %+v", clicks)
	}
	del, _ := findButton(*res.View, "Delete")
	res, err = c.OnCallback(ctx, ann, del.Data)
	if err != nil || res.View == nil || !strings.Contains(res.View.Text, "0</b> saved") {
		t.Fatalf("after delete: %v %+v", err, res)
	}
}

func TestSearchPromptFlow(t *testing.T) {
	c, data, _ := newCore(t)
	ctx := context.Background()
	u, _ := data.UpsertUser(ctx, 1, "", "Ann")
	data.Add(u.ID, model.Bookmark{Kind: "note", Title: "postgres tuning", Content: "use GIN"})
	menu, _ := c.OnText(ctx, ann, "/start")
	btn, _ := findButton(menu, "Search")
	res, err := c.OnCallback(ctx, ann, btn.Data)
	if err != nil || res.Prompt == "" {
		t.Fatalf("expected a prompt: %v %+v", err, res)
	}
	v, err := c.OnText(ctx, ann, "postgres") // используется как поисковый запрос, а не сохраняется как заметка
	if err != nil || !strings.Contains(v.Text, "Results for <b>postgres</b>") {
		t.Fatalf("%v %q", err, v.Text)
	}
	if _, ok := findButton(v, "postgres tuning"); !ok {
		t.Error("result button missing")
	}
	if n := len(data.Bookmarks); n != 1 {
		t.Errorf("search text must not be saved, bookmarks=%d", n)
	}
	if got := data.EventsOfType("search"); len(got) != 1 {
		t.Errorf("search events: %+v", got)
	}
}

func TestSearchCommandAndNote(t *testing.T) {
	c, data, _ := newCore(t)
	ctx := context.Background()
	if v, err := c.OnText(ctx, ann, "/note remember the milk"); err != nil || !strings.Contains(v.Text, "remember the milk") {
		t.Fatalf("%v %q", err, v.Text)
	}
	if len(data.Bookmarks) != 1 || data.Bookmarks[0].Kind != "note" {
		t.Errorf("%+v", data.Bookmarks)
	}
	if v, _ := c.OnText(ctx, ann, "/search milk@x"); !strings.Contains(v.Text, "Results for") {
		t.Errorf("%q", v.Text)
	}
}

func TestExpiredToken(t *testing.T) {
	c, _, _ := newCore(t)
	res, err := c.OnCallback(context.Background(), ann, "t-gone")
	if err != nil || res.View != nil || !strings.Contains(res.Toast, "expired") {
		t.Errorf("%v %+v", err, res)
	}
}

func TestVoiceMessageSavedAsAudio(t *testing.T) {
	c, data, _ := newCore(t)
	v, err := c.OnVoice(context.Background(), ann, 12, "")
	if err != nil || !strings.Contains(v.Text, "Voice note (12s)") {
		t.Fatalf("%v %q", err, v.Text)
	}
	if data.Bookmarks[0].Kind != "audio" {
		t.Errorf("%+v", data.Bookmarks[0])
	}
}
