"""Умное обогащение контента: разбор метаданных + автоматические теги и категории."""
import json
import re
from datetime import datetime, timezone
from typing import Any, Callable, Dict, List, Optional
from urllib.parse import urlparse

import httpx
from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, Field, model_validator
from pymongo.database import Database

from .config import Settings
from .deps import Fetcher, get_db, get_fetcher, get_settings
from .fetcher import BlockedURL, FetchError, fetch_html, parse_html
from .keywords import categorize, tfidf_keywords, tokenize

router = APIRouter(prefix="/api/v1/content", tags=["Content enrichment"])
MAX_TAGS = 6


class EnrichRequest(BaseModel):
    url: Optional[str] = Field(None, description="Page to fetch and analyse.", examples=["https://go.dev/blog/go1.22"])
    text: Optional[str] = Field(None, max_length=50000, description="Free text (note) to analyse instead of / in addition to a URL.")
    title: Optional[str] = Field(None, description="Optional title hint for notes.")
    save: bool = Field(False, description="Persist the parsed metadata in MongoDB `content_metadata`.")

    @model_validator(mode="after")
    def _need_input(self):
        if not (self.url or "").strip() and not (self.text or "").strip():
            raise ValueError("provide 'url' or 'text'")
        return self


class Keyword(BaseModel):
    term: str
    score: float


class EnrichResponse(BaseModel):
    url: Optional[str] = None
    kind: str
    title: str
    description: str = ""
    domain: str = ""
    language: str = ""
    category: Optional[str] = None
    tags: List[str]
    keywords: List[Keyword]
    source: str = Field(description="html | text | url_only")
    llm_used: bool = False
    saved: bool = False


def _clean_tag(t: str) -> str:
    return re.sub(r"[^a-z0-9+#\-]+", "-", t.lower()).strip("-")[:32]


def _llm_tags(settings: Settings, title: str, description: str, text: str,
              transport: Optional[httpx.BaseTransport] = None) -> Optional[Dict[str, Any]]:
    """Запрашивает теги у любого OpenAI-совместимого chat-эндпоинта. При ЛЮБОМ сбое возвращает None (вызывающий код переходит на запасной вариант)."""
    prompt = ("Return ONLY JSON like {\"tags\": [\"...\"], \"category\": \"...\"} with 3-6 short lowercase tags for this bookmark.\n"
              "Title: %s\nDescription: %s\nText: %s" % (title, description, text[:1500]))
    try:
        with httpx.Client(timeout=15.0, transport=transport) as c:
            r = c.post(settings.llm_api_url, headers={"Authorization": "Bearer " + settings.llm_api_key},
                       json={"model": settings.llm_model, "messages": [{"role": "user", "content": prompt}], "temperature": 0})
            r.raise_for_status()
            content = r.json()["choices"][0]["message"]["content"]
        m = re.search(r"\{.*\}", content, re.S)
        data = json.loads(m.group(0)) if m else None
        if isinstance(data, dict) and isinstance(data.get("tags"), list):
            return data
    except Exception:
        return None
    return None


def run_enrichment(req: EnrichRequest, db: Database, settings: Settings, fetcher: Optional[Fetcher] = None,
                   llm_transport: Optional[httpx.BaseTransport] = None) -> EnrichResponse:
    url = (req.url or "").strip() or None
    meta: Dict[str, str] = {}
    source = "text"
    final_url = url
    if url:
        try:
            html, final_url = fetcher(url) if fetcher else fetch_html(url, settings.enrich_allow_private)
            meta = parse_html(html)
            source = "html"
        except BlockedURL as e:
            raise HTTPException(422, str(e))
        except FetchError:
            # Мёртвую ссылку всё равно нужно уметь сохранить: деградируем до обогащения только по URL.
            meta = {}
            source = "text" if (req.text or "").strip() else "url_only"
    domain = ""
    if final_url:
        domain = (urlparse(final_url).hostname or "").lower()
        domain = domain[4:] if domain.startswith("www.") else domain

    body = ((req.text or "") + " " + meta.get("text", "")).strip()
    title = (req.title or meta.get("title") or "").strip()
    if not title:
        if req.text:
            title = req.text.strip().split("\n")[0][:80]
        elif final_url:
            p = urlparse(final_url)
            title = (p.hostname or "") + (p.path if p.path != "/" else "")
    description = meta.get("description", "") or (req.text or "")[:200]

    # Корпус для IDF: наборы терминов самых свежих обогащённых документов.
    corpus = [d.get("terms", []) for d in db.content_metadata.find({}, {"terms": 1}).sort("created_at", -1).limit(200)]
    url_words = " ".join(re.split(r"[/\-_.]+", urlparse(final_url).path)) if final_url else ""
    fields = [(title, 3.0), (meta.get("keywords", "").replace(",", " "), 3.0), (description, 2.0), (url_words, 1.5), (body, 1.0)]
    kws = tfidf_keywords(fields, corpus, top_k=10)
    category = categorize(tokenize(" ".join(f[0] for f in fields)), domain)

    tags: List[str] = []
    llm_used = False
    if settings.llm_enabled:
        out = _llm_tags(settings, title, description, body, llm_transport)
        if out:
            llm_used = True
            tags = [_clean_tag(str(t)) for t in out["tags"]]
            if not category and out.get("category"):
                category = _clean_tag(str(out["category"])) or None
    for term, _score in kws:
        if len(tags) >= MAX_TAGS:
            break
        tags.append(_clean_tag(term))
    tags = list(dict.fromkeys(t for t in tags if t))[:MAX_TAGS]

    resp = EnrichResponse(url=final_url, kind="link" if url else "note", title=title, description=description[:500],
                          domain=domain, language=meta.get("language", ""), category=category, tags=tags,
                          keywords=[Keyword(term=t, score=s) for t, s in kws], source=source, llm_used=llm_used)
    if req.save:
        doc = resp.model_dump(exclude={"saved"})
        doc["terms"] = [t for t, _ in tfidf_keywords(fields, None, top_k=60)]
        doc["created_at"] = datetime.now(timezone.utc)
        if final_url:
            db.content_metadata.replace_one({"url": final_url}, doc, upsert=True)
        else:
            db.content_metadata.insert_one(doc)
        resp.saved = True
    return resp


@router.post("/enrich", response_model=EnrichResponse, summary="Extract metadata, tags and category from a URL or text")
def enrich(req: EnrichRequest, db: Database = Depends(get_db), settings: Settings = Depends(get_settings),
           fetcher: Optional[Fetcher] = Depends(get_fetcher)):
    """Работает офлайн: ключевые слова по TF-IDF и категории по правилам. Если заданы `LLM_API_URL`
    и `LLM_API_KEY`, сначала теги предлагает OpenAI-совместимая модель (остальное добирает TF-IDF,
    он же служит запасным вариантом при сбое вызова LLM)."""
    return run_enrichment(req, db, settings, fetcher)
