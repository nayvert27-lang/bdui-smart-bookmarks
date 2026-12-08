package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"bdui-core/internal/api"
	"bdui-core/internal/bdui"
	"bdui-core/internal/enrich"
	"bdui-core/internal/model"
	"bdui-core/internal/seed"
	"bdui-core/internal/service"
	"bdui-core/internal/testutil"
)

type env struct {
	h    http.Handler
	data *testutil.FakeData
	enr  *testutil.FakeEnricher
}

func newEnv(t *testing.T) *env {
	t.Helper()
	screens := &testutil.FakeScreens{}
	if err := seed.Screens(context.Background(), screens); err != nil {
		t.Fatal(err)
	}
	data := testutil.NewFakeData()
	enr := &testutil.FakeEnricher{Res: &enrich.Result{Title: "Go 1.22", Description: "release notes", Domain: "go.dev", Category: "programming", Tags: []string{"golang", "release"}}}
	svc := &service.Service{Data: data, Enricher: enr}
	srv := &api.Server{Renderer: bdui.New(screens, data), Svc: svc}
	return &env{h: srv.Engine(), data: data, enr: enr}
}

func (e *env) do(method, path string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func TestHealth(t *testing.T) {
	if w := newEnv(t).do("GET", "/healthz", nil); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestScreenRequiresUserID(t *testing.T) {
	if w := newEnv(t).do("GET", "/api/v1/ui/screen/main_menu", nil); w.Code != 400 {
		t.Fatalf("code %d", w.Code)
	}
}

func TestScreenNotFound(t *testing.T) {
	if w := newEnv(t).do("GET", "/api/v1/ui/screen/ghost?user_id=1", nil); w.Code != 404 {
		t.Fatalf("code %d", w.Code)
	}
}

func TestScreenJSONContractAndImpressions(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/api/v1/ui/screen/main_menu?user_id=1&first_name=Ann", nil)
	if w.Code != 200 {
		t.Fatalf("code %d body %s", w.Code, w.Body)
	}
	var rs model.RenderedScreen
	if err := json.Unmarshal(w.Body.Bytes(), &rs); err != nil {
		t.Fatal(err)
	}
	if rs.Screen != "main_menu" || rs.Version != 1 || rs.Variant != "default" || len(rs.Components) == 0 {
		t.Fatalf("bad envelope %+v", rs)
	}
	if n := len(e.data.EventsOfType("impression")); n != 2 { // btn_search, btn_tags (закладок пока нет)
		t.Errorf("impressions recorded = %d", n)
	}
	e.data.Events = nil
	e.do("GET", "/api/v1/ui/screen/main_menu?user_id=1&track=0", nil)
	if len(e.data.Events) != 0 {
		t.Error("track=0 must not record events")
	}
}

func TestSaveLinkThenSearchAndRenderIt(t *testing.T) {
	e := newEnv(t)
	w := e.do("POST", "/api/v1/bookmarks", map[string]any{"user_id": 7, "text": "https://go.dev/blog/go1.22", "first_name": "Zed"})
	if w.Code != 201 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var b model.Bookmark
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if b.Kind != "link" || b.Title != "Go 1.22" || b.Domain != "go.dev" || len(b.Tags) != 3 {
		t.Errorf("enrichment not applied: %+v", b)
	}
	w = e.do("GET", "/api/v1/bookmarks?user_id=7&q=go", nil)
	var list struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if list.Count != 1 {
		t.Errorf("count %d", list.Count)
	}
	w = e.do("GET", "/api/v1/ui/screen/main_menu?user_id=7", nil)
	if !bytes.Contains(w.Body.Bytes(), []byte("Go 1.22")) {
		t.Errorf("saved bookmark should show up in main menu: %s", w.Body)
	}
}

func TestSaveNoteEnrichmentFailureStillSaves(t *testing.T) {
	e := newEnv(t)
	e.enr.Res, e.enr.Err = nil, context.DeadlineExceeded
	w := e.do("POST", "/api/v1/bookmarks", map[string]any{"user_id": 7, "text": "buy milk\nand eggs"})
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var b model.Bookmark
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if b.Kind != "note" || b.Title != "buy milk" || b.Content != "buy milk\nand eggs" {
		t.Errorf("%+v", b)
	}
}

func TestPostEvent(t *testing.T) {
	e := newEnv(t)
	w := e.do("POST", "/api/v1/ui/events", map[string]any{"user_id": 1, "screen": "main_menu", "version": 2, "button_id": "btn_search"})
	if w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := e.data.EventsOfType("click")
	if len(got) != 1 || got[0].ButtonID != "btn_search" || got[0].Version != 2 || got[0].Variant != "default" {
		t.Errorf("%+v", got)
	}
	if w := e.do("POST", "/api/v1/ui/events", map[string]any{"user_id": 1, "screen": "x"}); w.Code != 400 {
		t.Errorf("missing button_id should be 400, got %d", w.Code)
	}
	if w := e.do("POST", "/api/v1/ui/events", map[string]any{"user_id": 1, "screen": "x", "button_id": "b", "event_type": "search"}); w.Code != 400 {
		t.Errorf("clients may only report clicks, got %d", w.Code)
	}
}
