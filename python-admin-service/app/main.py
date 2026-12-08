import logging
import time
from contextlib import asynccontextmanager

from fastapi import Depends, FastAPI

from . import analytics, enrich, screens
from .deps import get_db, require_api_key

log = logging.getLogger("admin")

DESCRIPTION = """
Admin & intelligence side of **BDUI Smart Bookmarks**.

* **BDUI screens** – create/update/validate/version the JSON screens the Go service renders for the Telegram bot.
  Changes are live immediately: Go reads MongoDB on every request.
* **Content enrichment** – parse title/description/domain from a URL and derive tags + category (offline TF-IDF, optional LLM).
* **Analytics** – CTR per button / A-B variant and search metrics from PostgreSQL.
"""


@asynccontextmanager
async def lifespan(_: FastAPI):
    for attempt in range(20):  # ждём MongoDB при холодном старте
        try:
            screens.ensure_indexes(get_db())
            break
        except Exception as e:  # pragma: no cover - startup race only
            log.warning("waiting for mongo (%s)", e)
            time.sleep(2)
    yield


app = FastAPI(title="BDUI Admin & Content Intelligence API", version="1.0.0", description=DESCRIPTION, lifespan=lifespan)
app.include_router(screens.router, dependencies=[Depends(require_api_key)])
app.include_router(enrich.router)
app.include_router(analytics.router, dependencies=[Depends(require_api_key)])


@app.get("/healthz", tags=["Health"])
def healthz():
    return {"status": "ok"}
