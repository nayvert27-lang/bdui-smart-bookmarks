import mongomock
import pytest
from fastapi.testclient import TestClient

from app import deps
from app.config import Settings
from app.main import app
from app.screens import ensure_indexes

SAMPLE_HTML = """<!doctype html><html lang="en"><head>
<title>Go 1.22 is released</title>
<meta name="description" content="Range over integers, enhanced routing in net/http and a faster Go compiler.">
<meta property="og:site_name" content="The Go Blog">
<meta name="keywords" content="golang, release, compiler">
<style>.x{color:red}</style><script>var secret = "ignored";</script></head>
<body><h1>Go 1.22</h1><p>The Go team released Go 1.22 with a new range over integers feature.
The standard library router in net/http gains method and wildcard matching. The compiler produces faster code.</p></body></html>"""


class FakePg:
    """Записывает SQL и возвращает заготовленные строки по подстроке SQL."""

    def __init__(self, responses=None):
        self.calls = []
        self.responses = responses or {}

    def fetch_all(self, sql, params=()):
        self.calls.append((sql, list(params)))
        for key, rows in self.responses.items():
            if key in sql:
                return rows
        return []


@pytest.fixture
def db():
    d = mongomock.MongoClient().bdui
    ensure_indexes(d)
    return d


@pytest.fixture
def pg():
    return FakePg()


@pytest.fixture
def settings():
    return Settings()


@pytest.fixture
def client(db, pg, settings):
    fetched = {}

    def fake_fetcher(url):
        fetched["last"] = url
        return SAMPLE_HTML, url

    app.dependency_overrides[deps.get_db] = lambda: db
    app.dependency_overrides[deps.get_pg] = lambda: pg
    app.dependency_overrides[deps.get_settings] = lambda: settings
    app.dependency_overrides[deps.get_fetcher] = lambda: fake_fetcher
    c = TestClient(app)
    c.fetched = fetched
    yield c
    app.dependency_overrides.clear()
