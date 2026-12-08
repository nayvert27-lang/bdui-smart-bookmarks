"""Лёгкое извлечение ключевых слов (TF-IDF) без зависимостей и категоризация по правилам."""
import math
import re
from collections import Counter
from typing import Dict, Iterable, List, Optional, Sequence, Tuple

STOPWORDS = set("""
a about above after again against all also am an and any are as at be because been before being below between both
but by can could did do does doing down during each few for from further had has have having he her here hers him his
how i if in into is it its just like more most my no nor not now of off on once only or other our out over own same
she should so some such than that the their them then there these they this those through to too under until up us
use used using very was we were what when where which while who whom why will with would you your yours new get got
one two via per com www http https html page click read more home menu login sign share subscribe cookies cookie
privacy policy terms site website blog post posts article articles
""".split())

TOKEN_RE = re.compile(r"[a-zA-Z][a-zA-Z0-9+#\-]{2,}")

CATEGORIES: Dict[str, set] = {
    "programming": {"code", "python", "golang", "rust", "javascript", "typescript", "api", "compiler", "software", "developer",
                    "programming", "library", "framework", "github", "docker", "kubernetes", "backend", "frontend", "algorithm",
                    "function", "bug", "debug", "devops", "linux", "git", "sql", "database", "postgres", "postgresql", "mysql", "sqlite", "mongodb", "redis"},
    "ai": {"ai", "llm", "gpt", "neural", "machine", "learning", "model", "models", "transformer", "embedding", "inference", "prompt",
           "diffusion", "training", "dataset"},
    "news": {"news", "breaking", "government", "election", "minister", "president", "report", "reuters", "reported", "police"},
    "finance": {"stock", "stocks", "market", "markets", "invest", "investing", "crypto", "bitcoin", "bank", "inflation", "economy",
                "earnings", "revenue", "finance"},
    "science": {"research", "study", "scientists", "physics", "biology", "chemistry", "space", "nasa", "climate", "experiment", "quantum"},
    "design": {"design", "typography", "figma", "ux", "ui", "css", "layout", "color", "interface", "wireframe"},
    "health": {"health", "fitness", "nutrition", "workout", "sleep", "medical", "doctor", "diet", "mental", "wellness"},
    "cooking": {"recipe", "recipes", "cook", "cooking", "ingredients", "bake", "baking", "dinner", "kitchen"},
    "travel": {"travel", "trip", "hotel", "flight", "flights", "itinerary", "tourism", "destination"},
}

DOMAIN_CATEGORY = {
    "github.com": "programming", "gitlab.com": "programming", "stackoverflow.com": "programming", "go.dev": "programming",
    "pkg.go.dev": "programming", "docs.python.org": "programming", "postgresql.org": "programming", "mongodb.com": "programming",
    "arxiv.org": "science", "nature.com": "science", "youtube.com": "video", "youtu.be": "video", "vimeo.com": "video",
    "spotify.com": "audio", "soundcloud.com": "audio", "bloomberg.com": "finance", "reuters.com": "news", "bbc.com": "news",
}


def tokenize(text: str) -> List[str]:
    out = []
    for t in TOKEN_RE.findall(text.lower()):
        t = t.strip("-")
        if len(t) < 3 or t in STOPWORDS:
            continue
        out.append(t)
    return out


def tfidf_keywords(
    text_fields: Sequence[Tuple[str, float]],
    corpus_terms: Optional[Iterable[Iterable[str]]] = None,
    top_k: int = 8,
) -> List[Tuple[str, float]]:
    """text_fields: [(text, weight)], например [(title, 3), (description, 2), (body, 1)].
    IDF берётся из `corpus_terms` (наборы терминов ранее обогащённых документов). При пустом
    корпусе IDF постоянен, и ранжирование плавно вырождается во взвешенную частоту терминов."""
    tf: Counter = Counter()
    for text, weight in text_fields:
        for tok in tokenize(text or ""):
            tf[tok] += weight
    if not tf:
        return []
    df: Counter = Counter()
    n_docs = 0
    for terms in corpus_terms or []:
        n_docs += 1
        df.update(set(terms))
    scored = []
    for term, f in tf.items():
        idf = math.log((n_docs + 1) / (df.get(term, 0) + 1)) + 1.0
        scored.append((term, (1.0 + math.log(f)) * idf))
    # При равенстве предпочитаем более длинные и конкретные слова; порядок детерминирован.
    scored.sort(key=lambda kv: (-kv[1], -len(kv[0]), kv[0]))
    return [(t, round(s, 4)) for t, s in scored[:top_k]]


def categorize(tokens: Iterable[str], domain: str = "") -> Optional[str]:
    d = domain.lower()
    for key, cat in DOMAIN_CATEGORY.items():
        if d == key or d.endswith("." + key):
            return cat
    counts = Counter(tokens)
    best, best_score = None, 0
    for cat, vocab in CATEGORIES.items():
        score = sum(counts[w] for w in vocab if w in counts)
        if score > best_score:
            best, best_score = cat, score
    return best if best_score >= 2 else None
