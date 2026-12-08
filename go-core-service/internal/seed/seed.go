// Пакет seed при старте загружает в MongoDB шаблоны экранов BDUI по умолчанию.
package seed

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"log"

	"bdui-core/internal/model"
	"bdui-core/internal/store"
)

//go:embed screens/*.json
var screensFS embed.FS

// DefaultScreens разбирает встроенные шаблоны.
func DefaultScreens() ([]*model.Screen, error) {
	entries, err := screensFS.ReadDir("screens")
	if err != nil {
		return nil, err
	}
	var out []*model.Screen
	for _, e := range entries {
		raw, err := screensFS.ReadFile("screens/" + e.Name())
		if err != nil {
			return nil, err
		}
		var s model.Screen
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		s.Version, s.Variant, s.Status, s.CreatedBy = 1, "default", "published", "seed"
		out = append(out, &s)
	}
	return out, nil
}

// Screens вставляет каждый экран по умолчанию, которого ещё нет в базе. Существующие
// документы никогда не перезаписываются, поэтому правки через API админки переживают перезапуск.
func Screens(ctx context.Context, st store.ScreenStore) error {
	screens, err := DefaultScreens()
	if err != nil {
		return err
	}
	for _, s := range screens {
		inserted, err := st.InsertIfAbsent(ctx, s)
		if err != nil {
			return fmt.Errorf("seed %s: %w", s.Name, err)
		}
		if inserted {
			log.Printf("seeded screen %s v%d", s.Name, s.Version)
		}
	}
	return nil
}
