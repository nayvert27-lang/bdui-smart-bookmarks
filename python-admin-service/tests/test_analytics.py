from tests.conftest import FakePg
from app import deps
from app.main import app


def test_ctr_endpoint_computes_rates_and_binds_params(client, pg):
    pg.responses["GROUP BY screen_name, variant, button_id"] = [
        {"screen_name": "main_menu", "variant": "default", "button_id": "btn_search", "impressions": 200, "clicks": 50},
        {"screen_name": "main_menu", "variant": "default", "button_id": "btn_tags", "impressions": 0, "clicks": 0},
    ]
    r = client.get("/api/v1/analytics/ctr?days=30&screen=main_menu&variant=B")
    assert r.status_code == 200
    rows = r.json()
    assert rows[0] == {"screen": "main_menu", "variant": "default", "button_id": "btn_search", "impressions": 200, "clicks": 50, "ctr": 0.25}
    assert rows[1]["ctr"] is None  # никогда не делим на ноль
    sql, params = pg.calls[0]
    assert "screen_name = %s" in sql and "variant = %s" in sql and "main_menu" not in sql  # значения передаются параметрами, а не подставляются в строку
    assert params == [30, "main_menu", "B", 100]


def test_ctr_validates_days(client):
    assert client.get("/api/v1/analytics/ctr?days=0").status_code == 422


def test_ab_endpoint(client, pg):
    pg.responses["GROUP BY screen_name, variant ORDER"] = [
        {"screen_name": "main_menu", "variant": "default", "impressions": 100, "clicks": 10},
        {"screen_name": "main_menu", "variant": "B", "impressions": 100, "clicks": 20},
    ]
    rows = client.get("/api/v1/analytics/ab").json()
    assert [(r["variant"], r["ctr"]) for r in rows] == [("default", 0.1), ("B", 0.2)]


def test_search_metrics(client, pg):
    pg.responses["percentile_cont"] = [{"total": 10, "zero": 2, "avg_results": 3.456, "avg_latency": 1.2345, "p95_latency": 4.5}]
    pg.responses["GROUP BY 1 ORDER BY n DESC, q LIMIT 10"] = [{"q": "postgres", "n": 4, "avg_results": 2.0}]
    d = client.get("/api/v1/analytics/search?days=14").json()
    assert d["total_searches"] == 10 and d["zero_result_rate"] == 0.2 and d["avg_results"] == 3.46
    assert d["avg_latency_ms"] == 1.23 and d["p95_latency_ms"] == 4.5
    assert d["top_queries"][0] == {"query": "postgres", "searches": 4, "avg_results": 2.0}
    assert all(p[1][0] == 14 for p in pg.calls)


def test_search_metrics_with_no_data(client):
    d = client.get("/api/v1/analytics/search").json()
    assert d["total_searches"] == 0 and d["zero_result_rate"] is None and d["top_queries"] == []
