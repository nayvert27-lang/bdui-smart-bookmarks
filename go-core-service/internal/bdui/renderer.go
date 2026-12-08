package bdui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"bdui-core/internal/model"
	"bdui-core/internal/store"
)

var (
	ErrScreenNotFound   = errors.New("screen not found")
	ErrBookmarkNotFound = errors.New("bookmark not found")
)

// Request определяет, кто запрашивает какие данные.
type Request struct {
	TelegramID int64
	Username   string
	FirstName  string
	Variant    string            // необязательный принудительный вариант (отладка A/B)
	Params     map[string]string // q, tag, filter, bookmark_id, ...
}

// Result — отрисованный экран и подразумеваемые им события аналитики.
type Result struct {
	Screen model.RenderedScreen
	UserID int64
	Events []model.Event
}

type Renderer struct {
	Screens store.ScreenStore
	Data    store.DataStore
}

func New(s store.ScreenStore, d store.DataStore) *Renderer { return &Renderer{Screens: s, Data: d} }

// Render определяет экран `name` для запрашивающего пользователя.
func (r *Renderer) Render(ctx context.Context, name string, req Request) (*Result, error) {
	variants, err := r.Screens.PublishedVariants(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(variants) == 0 {
		return nil, ErrScreenNotFound
	}
	screen := pickVariant(variants, req.Variant, req.TelegramID)

	user, err := r.Data.UpsertUser(ctx, req.TelegramID, req.Username, req.FirstName)
	if err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}
	stats, err := r.Data.Stats(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("stats: %w", err)
	}

	rc := &renderCtx{r: r, ctx: ctx, user: user, screen: screen, params: req.Params, stats: stats}
	rc.vars = map[string]string{
		"user.first_name": user.FirstName,
		"user.username":   user.Username,
		"stats.total":     strconv.Itoa(stats.Total),
		"stats.unread":    strconv.Itoa(stats.Unread),
		"stats.notes":     strconv.Itoa(stats.Notes),
		"stats.links":     strconv.Itoa(stats.Links),
	}
	rc.conds = map[string]bool{
		"has_bookmarks": stats.Total > 0,
		"no_bookmarks":  stats.Total == 0,
		"has_unread":    stats.Unread > 0,
		"has_notes":     stats.Notes > 0,
		"has_query":     req.Params["q"] != "",
		"has_tag":       req.Params["tag"] != "",
	}
	for k, v := range req.Params {
		rc.vars["param."+k] = v
	}
	rc.vars["query"] = req.Params["q"]
	rc.vars["tag"] = req.Params["tag"]

	if raw := req.Params["bookmark_id"]; raw != "" {
		id, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil {
			return nil, ErrBookmarkNotFound
		}
		b, gerr := r.Data.GetBookmark(ctx, user.ID, id)
		if errors.Is(gerr, store.ErrNotFound) {
			return nil, ErrBookmarkNotFound
		} else if gerr != nil {
			return nil, gerr
		}
		rc.addBookmarkVars(b)
	}

	blocks, interest, boosted := applyUserRules(screen.Layout.Blocks, stats)
	for _, b := range blocks {
		if err := rc.renderBlock(b, rc.vars); err != nil {
			return nil, err
		}
	}

	pm := screen.Layout.ParseMode
	if pm == "" {
		pm = "HTML"
	}
	out := model.RenderedScreen{
		Screen: screen.Name, Version: screen.Version, Variant: screen.Variant, ParseMode: pm,
		Components: rc.components,
		Meta:       model.RenderMeta{TopInterest: interest, Boosted: boosted},
	}
	if out.Components == nil {
		out.Components = []model.Component{}
	}
	return &Result{Screen: out, UserID: user.ID, Events: rc.events}, nil
}

// pickVariant: принудительный вариант приоритетнее; иначе пользователи детерминированно распределяются
// по Telegram id между "default" и всеми опубликованными вариантами, кроме default.
func pickVariant(variants map[string]*model.Screen, forced string, tgID int64) *model.Screen {
	if s, ok := variants[forced]; ok && forced != "" {
		return s
	}
	def, hasDef := variants["default"]
	var others []string
	for v := range variants {
		if v != "default" {
			others = append(others, v)
		}
	}
	if len(others) == 0 {
		return def
	}
	sort.Strings(others)
	names := others
	if hasDef {
		names = append([]string{"default"}, others...)
	}
	idx := int(((tgID % int64(len(names))) + int64(len(names))) % int64(len(names)))
	return variants[names[idx]]
}

// applyUserRules реализует персонализацию по истории: главный интерес пользователя
// определяет, какие блоки BoostOn поднимаются вверх (ниже закреплённых блоков).
func applyUserRules(blocks []model.Block, st model.Stats) (out []model.Block, interest string, boosted []string) {
	switch {
	case st.Unread == 0 && st.Notes == 0:
		interest = ""
	case st.Notes > st.Unread:
		interest = "audio_notes"
	default:
		interest = "unread"
	}
	if interest == "" {
		return blocks, "", nil
	}
	lastPinned := -1
	for i, b := range blocks {
		if b.Pinned {
			lastPinned = i
		}
	}
	var head, boost, rest []model.Block
	for i, b := range blocks {
		switch {
		case i <= lastPinned:
			head = append(head, b)
		case b.BoostOn == interest:
			boost = append(boost, b)
			boosted = append(boosted, b.ID)
		default:
			rest = append(rest, b)
		}
	}
	out = append(append(append([]model.Block{}, head...), boost...), rest...)
	return out, interest, boosted
}

// ---------- контекст отрисовки на один запрос ----------

type renderCtx struct {
	r          *Renderer
	ctx        context.Context
	user       model.User
	screen     *model.Screen
	params     map[string]string
	stats      model.Stats
	vars       map[string]string
	conds      map[string]bool
	components []model.Component
	events     []model.Event
}

func (rc *renderCtx) addBookmarkVars(b *model.Bookmark) {
	rc.vars["bookmark.id"] = strconv.FormatInt(b.ID, 10)
	rc.vars["bookmark.title"] = b.Title
	rc.vars["bookmark.url"] = b.URL
	rc.vars["bookmark.domain"] = b.Domain
	rc.vars["bookmark.description"] = b.Description
	rc.vars["bookmark.content"] = b.Content
	rc.vars["bookmark.kind"] = b.Kind
	rc.vars["bookmark.icon"] = icon(b.Kind)
	rc.vars["bookmark.tags"] = strings.Join(prefixAll(b.Tags, "#"), " ")
	rc.vars["bookmark.status"] = map[bool]string{true: "Read", false: "Unread"}[b.IsRead]
	rc.conds["bookmark_unread"] = !b.IsRead
	rc.conds["bookmark_read"] = b.IsRead
	rc.conds["bookmark_has_url"] = b.URL != ""
}

func (rc *renderCtx) renderBlock(b model.Block, vars map[string]string) error {
	if !check(b.ShowIf, rc.conds) {
		return nil
	}
	switch b.Type {
	case model.BlockText:
		rc.components = append(rc.components, model.Component{ID: b.ID, Type: "text", Text: expand(b.Text, vars, true)})
	case model.BlockDivider:
		rc.components = append(rc.components, model.Component{ID: b.ID, Type: "divider"})
	case model.BlockButtonGrid:
		btns := rc.buttons(b.Buttons, vars)
		if len(btns) > 0 {
			rc.components = append(rc.components, model.Component{ID: b.ID, Type: "button_grid", Columns: colsOr(b.Columns, 2), Buttons: btns})
		}
	case model.BlockGroup:
		for _, c := range b.Children {
			if err := rc.renderBlock(c, vars); err != nil {
				return err
			}
		}
	case model.BlockBookmarkList:
		return rc.renderBookmarkList(b, vars)
	case model.BlockTagList:
		return rc.renderTagList(b, vars)
	default:
		return fmt.Errorf("block %q: unknown type %q", b.ID, b.Type)
	}
	return nil
}

func (rc *renderCtx) buttons(in []model.Button, vars map[string]string) []model.RenderedButton {
	var out []model.RenderedButton
	for _, bt := range in {
		if !check(bt.ShowIf, rc.conds) {
			continue
		}
		out = append(out, model.RenderedButton{ID: bt.ID, Text: expand(bt.Text, vars, false), Action: expandAction(bt.Action, vars)})
		rc.impression(bt.ID)
	}
	return out
}

func (rc *renderCtx) impression(buttonID string) {
	rc.events = append(rc.events, model.Event{UserID: rc.user.ID, Screen: rc.screen.Name, Version: rc.screen.Version,
		Variant: rc.screen.Variant, ButtonID: buttonID, EventType: "impression"})
}

func (rc *renderCtx) renderBookmarkList(b model.Block, vars map[string]string) error {
	f := model.BookmarkFilter{Limit: 5}
	if b.Source != nil && b.Source.Limit > 0 {
		f.Limit = b.Source.Limit
	}
	isSearch := false
	src := "recent"
	if b.Source != nil {
		src = b.Source.Type
	}
	switch src {
	case "unread":
		f.UnreadOnly = true
	case "notes":
		f.Notes = true
	case "auto":
		f.Query, f.Tag = rc.params["q"], rc.params["tag"]
		isSearch = f.Query != ""
		switch rc.params["filter"] {
		case "unread":
			f.UnreadOnly = true
		case "notes":
			f.Notes = true
		}
	}
	start := time.Now()
	items, err := rc.r.Data.ListBookmarks(rc.ctx, rc.user.ID, f)
	if err != nil {
		return fmt.Errorf("block %q: %w", b.ID, err)
	}
	if isSearch {
		rc.events = append(rc.events, model.Event{UserID: rc.user.ID, Screen: rc.screen.Name, Version: rc.screen.Version,
			Variant: rc.screen.Variant, ButtonID: b.ID, EventType: "search",
			Meta: map[string]any{"query": f.Query, "results": len(items), "latency_ms": float64(time.Since(start).Microseconds()) / 1000}})
	}
	if b.Text != "" {
		rc.components = append(rc.components, model.Component{ID: b.ID + "_title", Type: "text", Text: expand(b.Text, vars, true)})
	}
	if len(items) == 0 {
		if b.Empty != "" {
			rc.components = append(rc.components, model.Component{ID: b.ID + "_empty", Type: "text", Text: expand(b.Empty, vars, true)})
		}
		return nil
	}
	textTpl := b.ItemText
	if textTpl == "" {
		textTpl = "{{item.icon}} {{item.title}}"
	}
	action := b.ItemAction
	if action == nil {
		action = &model.Action{Type: model.ActionNavigate, Screen: "bookmark_card", Params: map[string]string{"bookmark_id": "{{item.id}}"}}
	}
	var btns []model.RenderedButton
	for _, it := range items {
		iv := mergeVars(vars, map[string]string{
			"item.id": strconv.FormatInt(it.ID, 10), "item.title": truncate(it.Title, 48), "item.icon": icon(it.Kind),
			"item.domain": it.Domain, "item.kind": it.Kind,
		})
		btns = append(btns, model.RenderedButton{ID: b.ID + "_item", Text: expand(textTpl, iv, false), Action: expandAction(action, iv)})
		rc.impression(b.ID + "_item")
	}
	rc.components = append(rc.components, model.Component{ID: b.ID, Type: "button_grid", Columns: colsOr(b.Columns, 1), Buttons: btns})
	return nil
}

func (rc *renderCtx) renderTagList(b model.Block, vars map[string]string) error {
	limit := 12
	if b.Source != nil && b.Source.Limit > 0 {
		limit = b.Source.Limit
	}
	tags, err := rc.r.Data.ListTags(rc.ctx, rc.user.ID, limit)
	if err != nil {
		return fmt.Errorf("block %q: %w", b.ID, err)
	}
	if b.Text != "" {
		rc.components = append(rc.components, model.Component{ID: b.ID + "_title", Type: "text", Text: expand(b.Text, vars, true)})
	}
	if len(tags) == 0 {
		if b.Empty != "" {
			rc.components = append(rc.components, model.Component{ID: b.ID + "_empty", Type: "text", Text: expand(b.Empty, vars, true)})
		}
		return nil
	}
	textTpl := b.ItemText
	if textTpl == "" {
		textTpl = "#{{item.name}} ({{item.count}})"
	}
	action := b.ItemAction
	if action == nil {
		action = &model.Action{Type: model.ActionNavigate, Screen: "search_results", Params: map[string]string{"tag": "{{item.name}}"}}
	}
	var btns []model.RenderedButton
	for _, t := range tags {
		iv := mergeVars(vars, map[string]string{"item.name": t.Name, "item.count": strconv.Itoa(t.Count)})
		btns = append(btns, model.RenderedButton{ID: b.ID + "_item", Text: expand(textTpl, iv, false), Action: expandAction(action, iv)})
		rc.impression(b.ID + "_item")
	}
	rc.components = append(rc.components, model.Component{ID: b.ID, Type: "button_grid", Columns: colsOr(b.Columns, 2), Buttons: btns})
	return nil
}

func colsOr(c, def int) int {
	if c < 1 || c > 4 {
		return def
	}
	return c
}

func icon(kind string) string {
	switch kind {
	case "note":
		return "📝"
	case "audio":
		return "🎙"
	default:
		return "🔗"
	}
}

func prefixAll(in []string, p string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = p + s
	}
	return out
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
