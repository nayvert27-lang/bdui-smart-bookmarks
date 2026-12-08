import httpx
import pytest

from app import fetcher
from app.config import Settings
from app.enrich import EnrichRequest, run_enrichment
from app.keywords import categorize, tfidf_keywords, tokenize


def test_enrich_url_extracts_metadata_and_tags(client):
    r = client.post("/api/v1/content/enrich", json={"url": "https://www.go.dev/blog/go1.22"})
    assert r.status_code == 200, r.text
    d = r.json()
    assert d["title"] == "Go 1.22 is released"
    assert d["description"].startswith("Range over integers")
    assert d["domain"] == "go.dev" and d["language"] == "en" and d["kind"] == "link" and d["source"] == "html"
    assert d["category"] == "programming"
    assert {"golang", "compiler"} <= set(d["tags"]) and len(d["tags"]) <= 6
    assert "secret" not in " ".join(k["term"] for k in d["keywords"])  # содержимое <script> игнорируется
    assert d["llm_used"] is False and d["saved"] is False


def test_enrich_text_note(client):
    r = client.post("/api/v1/content/enrich", json={"text": "Write a postgres migration for the tsvector search column and add a GIN index to postgres"})
    d = r.json()
    assert d["kind"] == "note" and d["source"] == "text" and d["domain"] == ""
    assert "postgres" in d["tags"] and d["category"] == "programming"
    assert d["title"].startswith("Write a postgres migration")


def test_enrich_requires_input(client):
    assert client.post("/api/v1/content/enrich", json={}).status_code == 422
    assert client.post("/api/v1/content/enrich", json={"url": "  ", "text": ""}).status_code == 422


def test_save_persists_metadata_and_feeds_idf(client, db):
    r = client.post("/api/v1/content/enrich", json={"url": "https://go.dev/blog/go1.22", "save": True})
    assert r.json()["saved"] is True
    doc = db.content_metadata.find_one({"url": "https://go.dev/blog/go1.22"})
    assert doc["title"] == "Go 1.22 is released" and doc["terms"] and doc["tags"]
    client.post("/api/v1/content/enrich", json={"url": "https://go.dev/blog/go1.22", "save": True})
    assert db.content_metadata.count_documents({"url": "https://go.dev/blog/go1.22"}) == 1  # upsert, а не дубликат


def test_dead_link_degrades_to_url_only(db):
    def boom(url):
        raise fetcher.FetchError("HTTP 404")

    d = run_enrichment(EnrichRequest(url="https://example.org/some-article-title"), db, Settings(), fetcher=boom)
    assert d.source == "url_only" and d.domain == "example.org" and d.title == "example.org/some-article-title"


def test_blocked_url_is_422(db):
    def blocked(url):
        raise fetcher.BlockedURL("host resolves to a non-public address")

    with pytest.raises(Exception) as ei:
        run_enrichment(EnrichRequest(url="http://169.254.169.254/latest/meta-data"), db, Settings(), fetcher=blocked)
    assert getattr(ei.value, "status_code", None) == 422


@pytest.mark.parametrize("url", ["http://127.0.0.1/", "http://localhost:8000/x", "http://169.254.169.254/", "http://10.0.0.5/", "ftp://example.com/x", "file:///etc/passwd"])
def test_ssrf_guard_blocks_private_and_non_http(url):
    with pytest.raises(fetcher.BlockedURL):
        fetcher.check_url_allowed(url)


def test_ssrf_guard_can_be_disabled_for_dev():
    fetcher.check_url_allowed("http://127.0.0.1:9/", allow_private=True)


def test_fetch_html_limits_and_redirects():
    def handler(request: httpx.Request):
        if request.url.path == "/r":
            return httpx.Response(302, headers={"location": "/final"})
        if request.url.path == "/final":
            return httpx.Response(200, headers={"content-type": "text/html"}, content=b"<title>Hi</title>" + b"x" * 2_000_000)
        return httpx.Response(200, headers={"content-type": "application/pdf"}, content=b"%PDF")

    t = httpx.MockTransport(handler)
    html, final = fetcher.fetch_html("http://example.test/r", allow_private=True, transport=t)
    assert final.endswith("/final") and len(html) <= fetcher.MAX_BYTES and "<title>Hi</title>" in html
    with pytest.raises(fetcher.FetchError):
        fetcher.fetch_html("http://example.test/doc", allow_private=True, transport=t)


def test_llm_tags_used_first_with_tfidf_fill(db):
    def handler(request: httpx.Request):
        assert request.headers["authorization"] == "Bearer k"
        return httpx.Response(200, json={"choices": [{"message": {"content": 'Sure: {"tags": ["Go Lang", "Release Notes"], "category": "Programming"}'}}]})

    s = Settings(llm_api_url="http://llm.test/v1/chat/completions", llm_api_key="k")
    d = run_enrichment(EnrichRequest(text="goroutines and channels explained with examples"), db, s, llm_transport=httpx.MockTransport(handler))
    assert d.llm_used and d.tags[:2] == ["go-lang", "release-notes"] and len(d.tags) <= 6


def test_llm_failure_falls_back_to_tfidf(db):
    s = Settings(llm_api_url="http://llm.test/x", llm_api_key="k")
    d = run_enrichment(EnrichRequest(text="postgres postgres indexing indexing guide"), db, s,
                       llm_transport=httpx.MockTransport(lambda r: httpx.Response(500)))
    assert d.llm_used is False and "postgres" in d.tags


def test_tokenize_drops_stopwords_and_short_tokens():
    assert tokenize("The quick brown fox is on the C++ page 42") == ["quick", "brown", "fox", "c++"]


def test_tfidf_idf_demotes_common_terms():
    fields = [("python deployment python guide", 1.0)]
    no_corpus = dict(tfidf_keywords(fields))
    corpus = [["python", "tutorial"]] * 20
    with_corpus = dict(tfidf_keywords(fields, corpus))
    assert no_corpus["python"] > no_corpus["deployment"]  # без корпуса побеждает частота
    assert with_corpus["deployment"] > with_corpus["python"]  # редкий термин побеждает, когда python встречается везде


def test_categorize_by_domain_and_vocabulary():
    assert categorize([], "www.youtube.com") == "video"
    assert categorize(["recipe", "dinner", "bake"]) == "cooking"
    assert categorize(["hello"]) is None
