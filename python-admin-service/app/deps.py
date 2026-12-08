"""Зависимости FastAPI. Тесты подменяют их на mongomock и заглушки."""
import hmac
from functools import lru_cache
from typing import Any, Callable, Dict, List, Optional, Sequence

from fastapi import Depends, Header, HTTPException
from pymongo import MongoClient
from pymongo.database import Database

from .config import Settings, load_settings


@lru_cache
def get_settings() -> Settings:
    return load_settings()


@lru_cache
def _mongo_client(uri: str) -> MongoClient:
    return MongoClient(uri, serverSelectionTimeoutMS=5000)


def require_api_key(x_api_key: Optional[str] = Header(default=None), settings: Settings = Depends(get_settings)) -> None:
    """Если задан ADMIN_API_KEY, требует совпадающий заголовок X-API-Key."""
    if settings.admin_api_key and not hmac.compare_digest(x_api_key or "", settings.admin_api_key):
        raise HTTPException(status_code=401, detail="invalid or missing API key")


def get_db() -> Database:
    s = get_settings()
    return _mongo_client(s.mongo_uri)[s.mongo_db]


class Pg:
    """Минимальный помощник для PostgreSQL только на чтение (пул соединений, строки-словари)."""

    def __init__(self, dsn: str):
        from psycopg2.pool import ThreadedConnectionPool

        self._pool = ThreadedConnectionPool(1, 5, dsn)

    def fetch_all(self, sql: str, params: Sequence[Any] = ()) -> List[Dict[str, Any]]:
        from psycopg2.extras import RealDictCursor

        conn = self._pool.getconn()
        try:
            with conn.cursor(cursor_factory=RealDictCursor) as cur:
                cur.execute(sql, params)
                rows = [dict(r) for r in cur.fetchall()]
            conn.rollback()  # только чтение: никогда не оставляем транзакцию открытой
            return rows
        finally:
            self._pool.putconn(conn)


@lru_cache
def _pg(dsn: str) -> Pg:
    return Pg(dsn)


def get_pg() -> Pg:
    return _pg(get_settings().database_url)


# Загрузчик принимает URL и возвращает (html, final_url). Подменяется в тестах.
Fetcher = Callable[[str], "tuple[str, str]"]


def get_fetcher() -> Optional[Fetcher]:
    return None  # None => использовать настоящий HTTP-загрузчик с защитой от SSRF
