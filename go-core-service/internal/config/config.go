// Пакет config читает конфигурацию сервиса из переменных окружения.
package config

import (
	"os"
	"strconv"
)

type Config struct {
	Port        string
	DatabaseURL string
	MongoURI    string
	MongoDB     string
	BotToken    string
	EnrichURL   string // базовый URL python-admin
	BDUIAPIURL  string // базовый URL, по которому клиент Telegram получает экраны
}

func Load() Config {
	return Config{
		Port:        get("PORT", "8080"),
		DatabaseURL: get("DATABASE_URL", "postgres://bookmarks:bookmarks@localhost:5432/bookmarks?sslmode=disable"),
		MongoURI:    get("MONGO_URI", "mongodb://localhost:27017"),
		MongoDB:     get("MONGO_DB", "bdui"),
		BotToken:    get("TELEGRAM_BOT_TOKEN", ""),
		EnrichURL:   get("ENRICH_URL", "http://localhost:8000"),
		BDUIAPIURL:  get("BDUI_API_URL", "http://localhost:8080"),
	}
}

func get(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

// GetInt — небольшой помощник для необязательных числовых настроек.
func GetInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}
