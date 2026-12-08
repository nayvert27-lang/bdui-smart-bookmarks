import pytest

from app import deps
from app.config import Settings
from app.main import app


@pytest.fixture
def keyed(client):
    app.dependency_overrides[deps.get_settings] = lambda: Settings(admin_api_key="secret")
    return client


def test_admin_and_analytics_require_key_when_configured(keyed):
    assert keyed.get("/api/v1/admin/screens").status_code == 401
    assert keyed.get("/api/v1/analytics/ab").status_code == 401
    assert keyed.get("/api/v1/admin/screens", headers={"X-API-Key": "wrong"}).status_code == 401
    assert keyed.get("/api/v1/admin/screens", headers={"X-API-Key": "secret"}).status_code == 200


def test_health_and_enrichment_stay_open(keyed):
    assert keyed.get("/healthz").status_code == 200
    r = keyed.post("/api/v1/content/enrich", json={"url": "https://example.com/post"})
    assert r.status_code == 200


def test_open_by_default(client):
    assert client.get("/api/v1/admin/screens").status_code == 200
