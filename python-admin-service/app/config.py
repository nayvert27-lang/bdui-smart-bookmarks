"""Настройки из переменных окружения (внешняя библиотека конфигурации не нужна)."""
import os
from dataclasses import dataclass


@dataclass(frozen=True)
class Settings:
    mongo_uri: str = "mongodb://localhost:27017"
    mongo_db: str = "bdui"
    database_url: str = "postgresql://bookmarks:bookmarks@localhost:5432/bookmarks"
    llm_api_url: str = ""
    llm_api_key: str = ""
    llm_model: str = "gpt-4o-mini"
    enrich_allow_private: bool = False
    admin_api_key: str = ""  # пусто: админ-API и аналитика открыты; задано: нужен заголовок X-API-Key

    @property
    def llm_enabled(self) -> bool:
        return bool(self.llm_api_url and self.llm_api_key)


def load_settings() -> Settings:
    e = os.environ.get
    return Settings(
        mongo_uri=e("MONGO_URI") or Settings.mongo_uri,
        mongo_db=e("MONGO_DB") or Settings.mongo_db,
        database_url=e("DATABASE_URL") or Settings.database_url,
        llm_api_url=e("LLM_API_URL", ""),
        llm_api_key=e("LLM_API_KEY", ""),
        llm_model=e("LLM_MODEL") or Settings.llm_model,
        enrich_allow_private=e("ENRICH_ALLOW_PRIVATE", "0") == "1",
        admin_api_key=e("ADMIN_API_KEY", ""),
    )
