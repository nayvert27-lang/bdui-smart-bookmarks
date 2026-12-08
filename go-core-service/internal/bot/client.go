package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bdui-core/internal/model"
)

// ScreenClient получает отрисованные экраны. Боевая реализация обращается по HTTP к
// публичному эндпоинту BDUI, поэтому бот — полноценный клиент API.
type ScreenClient interface {
	Fetch(ctx context.Context, name string, userID int64, firstName, username string, params map[string]string) (*model.RenderedScreen, error)
}

type HTTPClient struct {
	BaseURL string
	HTTP    *http.Client
}

func NewHTTPClient(base string) *HTTPClient {
	return &HTTPClient{BaseURL: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 10 * time.Second}}
}

func (c *HTTPClient) Fetch(ctx context.Context, name string, userID int64, firstName, username string, params map[string]string) (*model.RenderedScreen, error) {
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	q.Set("user_id", strconv.FormatInt(userID, 10))
	if firstName != "" {
		q.Set("first_name", firstName)
	}
	if username != "" {
		q.Set("username", username)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/v1/ui/screen/"+url.PathEscape(name)+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("screen %s: status %d", name, resp.StatusCode)
	}
	var rs model.RenderedScreen
	if err := json.NewDecoder(resp.Body).Decode(&rs); err != nil {
		return nil, err
	}
	return &rs, nil
}
