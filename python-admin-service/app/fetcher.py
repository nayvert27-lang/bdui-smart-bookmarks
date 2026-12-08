"""HTTP-загрузка с защитой от SSRF + разбор метаданных HTML (только стандартная библиотека)."""
import ipaddress
import socket
from html.parser import HTMLParser
from typing import Dict, List, Optional, Tuple
from urllib.parse import urljoin, urlparse

import httpx

MAX_BYTES = 1_000_000
MAX_REDIRECTS = 3
USER_AGENT = "SmartBookmarksBot/1.0 (+metadata fetch)"


class FetchError(Exception):
    pass


class BlockedURL(FetchError):
    pass


def check_url_allowed(url: str, allow_private: bool = False) -> None:
    """Отклоняет URL не http(s) и хосты, разрешающиеся в приватные, loopback, link-local и зарезервированные диапазоны.
    (Разрешение имени происходит ещё раз при соединении; атакующий с DNS-rebinding всё же может обойти эту
    проверку — для жёсткой изоляции запускайте сервис в сети без доступа к внутренним хостам.)"""
    p = urlparse(url)
    if p.scheme not in ("http", "https") or not p.hostname:
        raise BlockedURL("only absolute http(s) URLs are allowed")
    if allow_private:
        return
    try:
        infos = socket.getaddrinfo(p.hostname, p.port or (443 if p.scheme == "https" else 80), proto=socket.IPPROTO_TCP)
    except socket.gaierror as e:
        raise FetchError("cannot resolve %s: %s" % (p.hostname, e))
    for info in infos:
        ip = ipaddress.ip_address(info[4][0])
        if ip.is_private or ip.is_loopback or ip.is_link_local or ip.is_reserved or ip.is_multicast or ip.is_unspecified:
            raise BlockedURL("host %s resolves to a non-public address" % p.hostname)


def fetch_html(url: str, allow_private: bool = False, transport: Optional[httpx.BaseTransport] = None) -> Tuple[str, str]:
    """Возвращает (html, final_url). Редиректы выполняются вручную, поэтому каждый переход проверяется заново."""
    with httpx.Client(timeout=6.0, follow_redirects=False, headers={"User-Agent": USER_AGENT}, transport=transport) as client:
        current = url
        for _ in range(MAX_REDIRECTS + 1):
            check_url_allowed(current, allow_private)
            with client.stream("GET", current) as r:
                if r.is_redirect and r.headers.get("location"):
                    current = urljoin(current, r.headers["location"])
                    continue
                if r.status_code >= 400:
                    raise FetchError("upstream returned HTTP %d" % r.status_code)
                ctype = r.headers.get("content-type", "")
                if "html" not in ctype and "xml" not in ctype and ctype:
                    raise FetchError("unsupported content-type %r" % ctype)
                body = b""
                for chunk in r.iter_bytes():
                    body += chunk
                    if len(body) >= MAX_BYTES:
                        break
                enc = r.encoding or "utf-8"
                return body[:MAX_BYTES].decode(enc, errors="replace"), current
        raise FetchError("too many redirects")


class _Meta(HTMLParser):
    SKIP = {"script", "style", "noscript", "svg", "template", "head"}

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.title = ""
        self.meta: Dict[str, str] = {}
        self.lang = ""
        self._in_title = False
        self._skip = 0
        self._body: List[str] = []

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "html" and a.get("lang"):
            self.lang = a["lang"].split("-")[0].lower()
        elif tag == "title":
            self._in_title = True
        elif tag == "meta":
            key = (a.get("property") or a.get("name") or "").lower()
            if key and a.get("content") and key not in self.meta:
                self.meta[key] = a["content"].strip()
        elif tag in self.SKIP and tag != "head":
            self._skip += 1

    def handle_endtag(self, tag):
        if tag == "title":
            self._in_title = False
        elif tag in self.SKIP and tag != "head" and self._skip:
            self._skip -= 1

    def handle_data(self, data):
        if self._in_title:
            self.title += data
        elif not self._skip:
            s = data.strip()
            if s:
                self._body.append(s)

    @property
    def body_text(self) -> str:
        return " ".join(self._body)[:20000]


def parse_html(html: str) -> Dict[str, str]:
    p = _Meta()
    try:
        p.feed(html)
    except Exception:  # некорректный HTML никогда не должен ломать обогащение
        pass
    m = p.meta
    return {
        "title": (m.get("og:title") or p.title or m.get("twitter:title") or "").strip(),
        "description": (m.get("og:description") or m.get("description") or m.get("twitter:description") or "").strip(),
        "site_name": m.get("og:site_name", ""),
        "keywords": m.get("keywords", ""),
        "language": p.lang or m.get("og:locale", "")[:2].lower(),
        "text": p.body_text,
    }
