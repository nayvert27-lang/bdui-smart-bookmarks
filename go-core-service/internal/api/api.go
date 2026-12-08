// Пакет api предоставляет REST API доставки BDUI (Gin).
package api

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"bdui-core/internal/bdui"
	"bdui-core/internal/model"
	"bdui-core/internal/service"
	"bdui-core/internal/store"

	"github.com/gin-gonic/gin"
)

type Server struct {
	Renderer *bdui.Renderer
	Svc      *service.Service
}

func (s *Server) Engine() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), gin.Logger())
	r.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	v1 := r.Group("/api/v1")
	v1.GET("/ui/screen/:screen_name", s.getScreen)
	v1.POST("/ui/events", s.postEvent)
	v1.POST("/bookmarks", s.postBookmark)
	v1.GET("/bookmarks", s.listBookmarks)
	return r
}

type errBody struct {
	Error string `json:"error"`
}

func bad(c *gin.Context, code int, msg string) { c.AbortWithStatusJSON(code, errBody{msg}) }

func userID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Query("user_id"), 10, 64)
	if err != nil || id == 0 {
		bad(c, http.StatusBadRequest, "user_id (Telegram id) query parameter is required")
		return 0, false
	}
	return id, true
}

var reserved = map[string]bool{"user_id": true, "first_name": true, "username": true, "variant": true, "track": true}

// GET /api/v1/ui/screen/{screen_name}?user_id=1&q=go&tag=x&filter=unread&bookmark_id=3&variant=B
func (s *Server) getScreen(c *gin.Context) {
	uid, ok := userID(c)
	if !ok {
		return
	}
	params := map[string]string{}
	for k, v := range c.Request.URL.Query() {
		if !reserved[k] && len(v) > 0 {
			params[k] = v[0]
		}
	}
	res, err := s.Renderer.Render(c.Request.Context(), c.Param("screen_name"), bdui.Request{
		TelegramID: uid, Username: c.Query("username"), FirstName: c.Query("first_name"),
		Variant: c.Query("variant"), Params: params,
	})
	switch {
	case errors.Is(err, bdui.ErrScreenNotFound), errors.Is(err, bdui.ErrBookmarkNotFound):
		bad(c, http.StatusNotFound, err.Error())
		return
	case err != nil:
		log.Printf("render %s: %v", c.Param("screen_name"), err)
		bad(c, http.StatusInternalServerError, "failed to render screen")
		return
	}
	if c.Query("track") != "0" {
		if err := s.Svc.Data.RecordEvents(c.Request.Context(), res.Events); err != nil {
			log.Printf("record events: %v", err) // аналитика никогда не должна ломать отрисовку
		}
	}
	c.JSON(http.StatusOK, res.Screen)
}

type eventReq struct {
	UserID    int64  `json:"user_id" binding:"required"`
	Screen    string `json:"screen" binding:"required"`
	Version   int    `json:"version"`
	Variant   string `json:"variant"`
	ButtonID  string `json:"button_id" binding:"required"`
	EventType string `json:"event_type"`
}

// POST /api/v1/ui/events — сообщить о клике из любого клиента BDUI.
func (s *Server) postEvent(c *gin.Context) {
	var in eventReq
	if err := c.ShouldBindJSON(&in); err != nil {
		bad(c, http.StatusBadRequest, err.Error())
		return
	}
	if in.EventType != "" && in.EventType != "click" {
		bad(c, http.StatusBadRequest, "only event_type=click can be reported by clients")
		return
	}
	if err := s.Svc.RecordClick(c.Request.Context(), service.TGUser{ID: in.UserID}, in.Screen, in.Version, in.Variant, in.ButtonID); err != nil {
		log.Printf("record click: %v", err)
		bad(c, http.StatusInternalServerError, "failed to record event")
		return
	}
	c.Status(http.StatusAccepted)
}

type saveReq struct {
	UserID    int64  `json:"user_id" binding:"required"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	Text      string `json:"text" binding:"required"`
}

// POST /api/v1/bookmarks — сохранить ссылку или заметку (тот же путь кода, что и у Telegram-бота).
func (s *Server) postBookmark(c *gin.Context) {
	var in saveReq
	if err := c.ShouldBindJSON(&in); err != nil {
		bad(c, http.StatusBadRequest, err.Error())
		return
	}
	b, err := s.Svc.Save(c.Request.Context(), service.TGUser{ID: in.UserID, Username: in.Username, FirstName: in.FirstName}, in.Text)
	if err != nil {
		log.Printf("save: %v", err)
		bad(c, http.StatusInternalServerError, "failed to save")
		return
	}
	c.JSON(http.StatusCreated, b)
}

// GET /api/v1/bookmarks?user_id=1&q=postgres&tag=database&filter=unread
func (s *Server) listBookmarks(c *gin.Context) {
	uid, ok := userID(c)
	if !ok {
		return
	}
	user, err := s.Svc.Data.UpsertUser(c.Request.Context(), uid, c.Query("username"), c.Query("first_name"))
	if err != nil {
		bad(c, http.StatusInternalServerError, "failed to load user")
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	f := model.BookmarkFilter{Query: c.Query("q"), Tag: c.Query("tag"), UnreadOnly: c.Query("filter") == "unread", Notes: c.Query("filter") == "notes", Limit: limit}
	items, err := s.Svc.Data.ListBookmarks(c.Request.Context(), user.ID, f)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		bad(c, http.StatusInternalServerError, "failed to list")
		return
	}
	if items == nil {
		items = []model.Bookmark{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "count": len(items)})
}
