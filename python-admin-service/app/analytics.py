"""Аналитика и отчётность по `ui_click_events` в PostgreSQL."""
from typing import Any, Dict, List, Optional

from fastapi import APIRouter, Depends, Query
from pydantic import BaseModel

from .deps import Pg, get_pg

router = APIRouter(prefix="/api/v1/analytics", tags=["Analytics"])


class ButtonCTR(BaseModel):
    screen: str
    variant: str
    button_id: str
    impressions: int
    clicks: int
    ctr: Optional[float]


class VariantCTR(BaseModel):
    screen: str
    variant: str
    impressions: int
    clicks: int
    ctr: Optional[float]


class QueryStat(BaseModel):
    query: str
    searches: int
    avg_results: float


class SearchMetrics(BaseModel):
    days: int
    total_searches: int
    zero_result_searches: int
    zero_result_rate: Optional[float]
    avg_results: Optional[float]
    avg_latency_ms: Optional[float]
    p95_latency_ms: Optional[float]
    top_queries: List[QueryStat]
    zero_result_queries: List[QueryStat]


def _ctr(clicks: int, impressions: int) -> Optional[float]:
    return round(clicks / impressions, 4) if impressions else None


@router.get("/ctr", response_model=List[ButtonCTR], summary="Click-through rate per BDUI button")
def button_ctr(days: int = Query(7, ge=1, le=365), screen: Optional[str] = None, variant: Optional[str] = None,
               limit: int = Query(100, ge=1, le=500), pg: Pg = Depends(get_pg)):
    """CTR = клики / показы. Показ записывается каждый раз при отрисовке экрана с этой кнопкой."""
    where = ["created_at >= now() - make_interval(days => %s)", "event_type IN ('impression', 'click')", "button_id <> ''"]
    params: List[Any] = [days]
    if screen:
        where.append("screen_name = %s")
        params.append(screen)
    if variant:
        where.append("variant = %s")
        params.append(variant)
    params.append(limit)
    rows = pg.fetch_all(
        "SELECT screen_name, variant, button_id, "
        "count(*) FILTER (WHERE event_type = 'impression') AS impressions, "
        "count(*) FILTER (WHERE event_type = 'click') AS clicks "
        "FROM ui_click_events WHERE " + " AND ".join(where) +
        " GROUP BY screen_name, variant, button_id ORDER BY clicks DESC, impressions DESC LIMIT %s", params)
    return [ButtonCTR(screen=r["screen_name"], variant=r["variant"], button_id=r["button_id"], impressions=r["impressions"],
                      clicks=r["clicks"], ctr=_ctr(r["clicks"], r["impressions"])) for r in rows]


@router.get("/ab", response_model=List[VariantCTR], summary="Aggregate CTR per screen variant (A/B comparison)")
def variant_ctr(days: int = Query(7, ge=1, le=365), pg: Pg = Depends(get_pg)):
    rows = pg.fetch_all(
        "SELECT screen_name, variant, "
        "count(*) FILTER (WHERE event_type = 'impression') AS impressions, "
        "count(*) FILTER (WHERE event_type = 'click') AS clicks "
        "FROM ui_click_events WHERE created_at >= now() - make_interval(days => %s) AND event_type IN ('impression','click') "
        "GROUP BY screen_name, variant ORDER BY screen_name, variant", [days])
    return [VariantCTR(screen=r["screen_name"], variant=r["variant"], impressions=r["impressions"], clicks=r["clicks"],
                       ctr=_ctr(r["clicks"], r["impressions"])) for r in rows]


@router.get("/search", response_model=SearchMetrics, summary="Search performance: volume, zero-result rate, latency, top queries")
def search_metrics(days: int = Query(7, ge=1, le=365), pg: Pg = Depends(get_pg)):
    base = "FROM ui_click_events WHERE event_type = 'search' AND created_at >= now() - make_interval(days => %s)"
    summary: Dict[str, Any] = (pg.fetch_all(
        "SELECT count(*) AS total, "
        "count(*) FILTER (WHERE (meta->>'results')::int = 0) AS zero, "
        "avg((meta->>'results')::float) AS avg_results, "
        "avg((meta->>'latency_ms')::float) AS avg_latency, "
        "percentile_cont(0.95) WITHIN GROUP (ORDER BY (meta->>'latency_ms')::float) AS p95_latency " + base, [days]) or [{}])[0]
    top = pg.fetch_all(
        "SELECT lower(meta->>'query') AS q, count(*) AS n, avg((meta->>'results')::float) AS avg_results " + base +
        " GROUP BY 1 ORDER BY n DESC, q LIMIT 10", [days])
    zero = pg.fetch_all(
        "SELECT lower(meta->>'query') AS q, count(*) AS n, 0.0 AS avg_results " + base +
        " AND (meta->>'results')::int = 0 GROUP BY 1 ORDER BY n DESC, q LIMIT 10", [days])
    total = int(summary.get("total") or 0)
    zero_n = int(summary.get("zero") or 0)

    def f(v, nd=2):
        return round(float(v), nd) if v is not None else None

    return SearchMetrics(
        days=days, total_searches=total, zero_result_searches=zero_n,
        zero_result_rate=round(zero_n / total, 4) if total else None,
        avg_results=f(summary.get("avg_results")), avg_latency_ms=f(summary.get("avg_latency")), p95_latency_ms=f(summary.get("p95_latency")),
        top_queries=[QueryStat(query=r["q"], searches=r["n"], avg_results=f(r["avg_results"]) or 0.0) for r in top],
        zero_result_queries=[QueryStat(query=r["q"], searches=r["n"], avg_results=0.0) for r in zero])
