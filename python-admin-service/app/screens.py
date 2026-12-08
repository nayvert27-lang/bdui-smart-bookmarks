"""API управления конфигурацией BDUI: CRUD и версионирование документов экранов в MongoDB.

Модель хранения (коллекция `ui_screens`): один документ на (name, variant, version).
Сервис на Go для каждого варианта отдаёт максимальную версию со статусом "published",
поэтому любая запись здесь вступает в силу со следующего запроса — без перезапуска Go или бота."""
from datetime import datetime, timezone
from typing import Any, Dict, List, Optional

from fastapi import APIRouter, Body, Depends, HTTPException, Query, Response
from pydantic import ValidationError
from pymongo.database import Database
from pymongo.errors import DuplicateKeyError

from .deps import get_db
from .schemas import (
    VARIANT_RE, ScreenCreate, ScreenDoc, ScreenSummary, ScreenUpdate, ValidationReport, Layout,
)

router = APIRouter(prefix="/api/v1/admin/screens", tags=["BDUI screens"])

VariantQ = Query("default", pattern=VARIANT_RE, description="Screen variant (A/B). 'default' is the base layout.")


def _now() -> datetime:
    return datetime.now(timezone.utc).replace(microsecond=0)


def ensure_indexes(db: Database) -> None:
    db.ui_screens.create_index([("name", 1), ("variant", 1), ("version", -1)], unique=True, name="uniq_name_variant_version")
    db.ui_screens.create_index([("name", 1), ("status", 1)], name="name_status")
    db.content_metadata.create_index("url", name="url")
    db.content_metadata.create_index([("created_at", -1)], name="created_at")


def _doc_out(d: Dict[str, Any]) -> Dict[str, Any]:
    d = dict(d)
    d.pop("_id", None)
    return d


def _layout_dump(layout: Layout) -> Dict[str, Any]:
    return layout.model_dump(exclude_none=True)


def _warnings(db: Database, name: str, layout: Layout) -> List[str]:
    known = set(db.ui_screens.distinct("name")) | {name}
    return ["navigate target %r does not exist yet" % t for t in layout.navigate_targets() if t not in known]


def _insert_new_version(db: Database, name: str, variant: str, status: str, description: str,
                        layout: Layout, created_by: str, first: bool = False) -> Dict[str, Any]:
    for _ in range(5):  # повтор при конкурирующих записях (арбитр — уникальный индекс)
        last = db.ui_screens.find_one({"name": name, "variant": variant}, sort=[("version", -1)])
        if first and last:
            raise HTTPException(409, "screen %r variant %r already exists; use PUT to create a new version" % (name, variant))
        version = (last["version"] + 1) if last else 1
        now = _now()
        doc = {"name": name, "variant": variant, "version": version, "status": status, "description": description,
               "layout": _layout_dump(layout), "created_by": created_by, "created_at": now, "updated_at": now}
        try:
            db.ui_screens.insert_one(dict(doc))
            return doc
        except DuplicateKeyError:
            continue
    raise HTTPException(409, "concurrent update, please retry")


def _get_doc(db: Database, name: str, variant: str, version: Optional[int]) -> Dict[str, Any]:
    if version is not None:
        d = db.ui_screens.find_one({"name": name, "variant": variant, "version": version})
    else:
        d = db.ui_screens.find_one({"name": name, "variant": variant, "status": "published"}, sort=[("version", -1)]) \
            or db.ui_screens.find_one({"name": name, "variant": variant}, sort=[("version", -1)])
    if not d:
        raise HTTPException(404, "screen %r (variant %r%s) not found" % (name, variant, "" if version is None else ", v%d" % version))
    return _doc_out(d)


@router.post("", response_model=ScreenDoc, status_code=201, summary="Create a screen (version 1)")
def create_screen(body: ScreenCreate, response: Response, db: Database = Depends(get_db)):
    doc = _insert_new_version(db, body.name, body.variant, body.status, body.description, body.layout, body.created_by, first=True)
    w = _warnings(db, body.name, body.layout)
    if w:
        response.headers["X-BDUI-Warnings"] = "; ".join(w)
    return _doc_out(doc)


@router.get("", response_model=List[ScreenSummary], summary="List screens (latest state per name+variant)")
def list_screens(status: Optional[str] = Query(None, pattern="^(draft|published)$"), name: Optional[str] = None,
                 db: Database = Depends(get_db)):
    q: Dict[str, Any] = {}
    if name:
        q["name"] = name
    groups: Dict[tuple, Dict[str, Any]] = {}
    for d in db.ui_screens.find(q).sort("version", 1):
        g = groups.setdefault((d["name"], d["variant"]), {"name": d["name"], "variant": d["variant"], "published_version": None})
        g.update(latest_version=d["version"], status=d["status"], description=d.get("description", ""), updated_at=d["updated_at"])
        if d["status"] == "published":
            g["published_version"] = d["version"]
    out = [ScreenSummary(**g) for g in groups.values()]
    if status:
        out = [s for s in out if s.status == status]
    return sorted(out, key=lambda s: (s.name, s.variant))


@router.get("/{name}", response_model=ScreenDoc, summary="Get the live (latest published) version, or a specific one")
def get_screen(name: str, variant: str = VariantQ, version: Optional[int] = Query(None, ge=1), db: Database = Depends(get_db)):
    return _get_doc(db, name, variant, version)


@router.get("/{name}/versions", response_model=List[ScreenSummary], summary="Version history")
def list_versions(name: str, variant: str = VariantQ, db: Database = Depends(get_db)):
    docs = list(db.ui_screens.find({"name": name, "variant": variant}).sort("version", -1))
    if not docs:
        raise HTTPException(404, "screen %r (variant %r) not found" % (name, variant))
    return [ScreenSummary(name=d["name"], variant=d["variant"], latest_version=d["version"],
                          published_version=d["version"] if d["status"] == "published" else None,
                          status=d["status"], description=d.get("description", ""), updated_at=d["updated_at"]) for d in docs]


@router.put("/{name}", response_model=ScreenDoc, summary="Update = publish a NEW version (history is kept)")
def update_screen(name: str, body: ScreenUpdate, response: Response, variant: str = VariantQ, db: Database = Depends(get_db)):
    last = db.ui_screens.find_one({"name": name, "variant": variant}, sort=[("version", -1)])
    if not last:
        raise HTTPException(404, "screen %r (variant %r) not found; create it with POST first" % (name, variant))
    desc = body.description if body.description is not None else last.get("description", "")
    doc = _insert_new_version(db, name, variant, body.status, desc, body.layout, body.created_by)
    w = _warnings(db, name, body.layout)
    if w:
        response.headers["X-BDUI-Warnings"] = "; ".join(w)
    return _doc_out(doc)


@router.post("/{name}/publish", response_model=ScreenDoc, summary="Publish an existing draft version")
def publish_version(name: str, version: int = Query(..., ge=1), variant: str = VariantQ, db: Database = Depends(get_db)):
    res = db.ui_screens.find_one_and_update(
        {"name": name, "variant": variant, "version": version},
        {"$set": {"status": "published", "updated_at": _now()}}, return_document=True)
    if not res:
        raise HTTPException(404, "version not found")
    return _doc_out(res)


@router.post("/{name}/rollback", response_model=ScreenDoc, summary="Roll back by re-publishing an old version as a new one")
def rollback(name: str, to_version: int = Query(..., ge=1), variant: str = VariantQ, db: Database = Depends(get_db)):
    old = _get_doc(db, name, variant, to_version)
    layout = Layout.model_validate(old["layout"])
    doc = _insert_new_version(db, name, variant, "published", "rollback to v%d" % to_version, layout, "admin")
    return _doc_out(doc)


@router.delete("/{name}", status_code=204, summary="Delete one version, or every version of a variant")
def delete_screen(name: str, variant: str = VariantQ, version: Optional[int] = Query(None, ge=1), db: Database = Depends(get_db)):
    q: Dict[str, Any] = {"name": name, "variant": variant}
    if version is not None:
        q["version"] = version
    if db.ui_screens.delete_many(q).deleted_count == 0:
        raise HTTPException(404, "nothing to delete")
    return Response(status_code=204)


@router.post("/validate", response_model=ValidationReport, summary="Dry-run validation of a screen body (nothing is stored)")
def validate_screen(body: Dict[str, Any] = Body(..., examples=[{"name": "main_menu", "layout": {"blocks": [{"id": "h", "type": "text", "text": "Hi"}]}}]),
                    db: Database = Depends(get_db)):
    try:
        parsed = ScreenCreate.model_validate(body)
    except ValidationError as e:
        errs = ["%s: %s" % (".".join(str(p) for p in err["loc"]), err["msg"]) for err in e.errors()]
        return ValidationReport(valid=False, errors=errs)
    return ValidationReport(valid=True, warnings=_warnings(db, parsed.name, parsed.layout))
