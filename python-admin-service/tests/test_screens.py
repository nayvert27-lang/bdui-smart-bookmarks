import copy
import glob
import json
import os

import pytest

from app.schemas import ScreenCreate

LAYOUT = {"parse_mode": "HTML", "blocks": [
    {"id": "header", "type": "text", "text": "Hello {{user.first_name}}"},
    {"id": "actions", "type": "button_grid", "columns": 2, "buttons": [
        {"id": "btn_tags", "text": "Tags", "action": {"type": "navigate", "screen": "tag_filter"}}]},
]}


def body(name="main_menu", **kw):
    b = {"name": name, "layout": copy.deepcopy(LAYOUT), "description": "home"}
    b.update(kw)
    return b


def test_create_and_get(client, db):
    r = client.post("/api/v1/admin/screens", json=body())
    assert r.status_code == 201, r.text
    d = r.json()
    assert (d["name"], d["version"], d["variant"], d["status"]) == ("main_menu", 1, "default", "published")
    assert "X-BDUI-Warnings" in r.headers  # экрана tag_filter ещё нет
    got = client.get("/api/v1/admin/screens/main_menu").json()
    assert got["layout"]["blocks"][0]["text"] == "Hello {{user.first_name}}"
    # хранится ровно так, как ожидает сервис на Go: поля верхнего уровня + layout.blocks
    raw = db.ui_screens.find_one({"name": "main_menu"})
    assert raw["status"] == "published" and raw["variant"] == "default" and raw["layout"]["blocks"][1]["buttons"][0]["id"] == "btn_tags"


def test_duplicate_create_conflicts(client):
    assert client.post("/api/v1/admin/screens", json=body()).status_code == 201
    assert client.post("/api/v1/admin/screens", json=body()).status_code == 409


def test_put_creates_new_version_and_keeps_history(client):
    client.post("/api/v1/admin/screens", json=body())
    new_layout = copy.deepcopy(LAYOUT)
    new_layout["blocks"][0]["text"] = "Welcome back!"
    r = client.put("/api/v1/admin/screens/main_menu", json={"layout": new_layout})
    assert r.status_code == 200 and r.json()["version"] == 2
    assert r.json()["description"] == "home"  # унаследовано
    assert client.get("/api/v1/admin/screens/main_menu").json()["layout"]["blocks"][0]["text"] == "Welcome back!"
    assert client.get("/api/v1/admin/screens/main_menu?version=1").json()["layout"]["blocks"][0]["text"].startswith("Hello")
    versions = client.get("/api/v1/admin/screens/main_menu/versions").json()
    assert [v["latest_version"] for v in versions] == [2, 1]


def test_draft_is_not_live_until_published(client):
    client.post("/api/v1/admin/screens", json=body())
    nl = copy.deepcopy(LAYOUT)
    nl["blocks"][0]["text"] = "DRAFT"
    assert client.put("/api/v1/admin/screens/main_menu", json={"layout": nl, "status": "draft"}).json()["version"] == 2
    assert client.get("/api/v1/admin/screens/main_menu").json()["version"] == 1  # опубликованная версия не изменилась
    assert client.post("/api/v1/admin/screens/main_menu/publish?version=2").status_code == 200
    assert client.get("/api/v1/admin/screens/main_menu").json()["version"] == 2


def test_rollback_creates_new_version_from_old(client):
    client.post("/api/v1/admin/screens", json=body())
    nl = copy.deepcopy(LAYOUT)
    nl["blocks"][0]["text"] = "bad release"
    client.put("/api/v1/admin/screens/main_menu", json={"layout": nl})
    r = client.post("/api/v1/admin/screens/main_menu/rollback?to_version=1")
    assert r.status_code == 200 and r.json()["version"] == 3
    assert client.get("/api/v1/admin/screens/main_menu").json()["layout"]["blocks"][0]["text"].startswith("Hello")


def test_variants_are_independent(client):
    client.post("/api/v1/admin/screens", json=body())
    b = body(variant="B")
    b["layout"]["blocks"][0]["text"] = "Variant B"
    assert client.post("/api/v1/admin/screens", json=b).status_code == 201
    assert client.get("/api/v1/admin/screens/main_menu?variant=B").json()["layout"]["blocks"][0]["text"] == "Variant B"
    listing = client.get("/api/v1/admin/screens").json()
    assert [(s["name"], s["variant"]) for s in listing] == [("main_menu", "B"), ("main_menu", "default")]
    assert client.get("/api/v1/admin/screens?status=draft").json() == []


def test_delete_version_then_all(client):
    client.post("/api/v1/admin/screens", json=body())
    client.put("/api/v1/admin/screens/main_menu", json={"layout": LAYOUT})
    assert client.delete("/api/v1/admin/screens/main_menu?version=2").status_code == 204
    assert client.get("/api/v1/admin/screens/main_menu").json()["version"] == 1
    assert client.delete("/api/v1/admin/screens/main_menu").status_code == 204
    assert client.get("/api/v1/admin/screens/main_menu").status_code == 404
    assert client.delete("/api/v1/admin/screens/main_menu").status_code == 404


def test_put_unknown_screen_404(client):
    assert client.put("/api/v1/admin/screens/ghost", json={"layout": LAYOUT}).status_code == 404


@pytest.mark.parametrize("mutate, fragment", [
    (lambda l: l["blocks"].append({"id": "x", "type": "carousel"}), "carousel"),
    (lambda l: l["blocks"].append({"id": "x", "type": "text"}), "requires 'text'"),
    (lambda l: l["blocks"][0].update(show_ff="x"), "show_ff"),
    (lambda l: l["blocks"][0].update(show_if="nonsense"), "unknown condition"),
    (lambda l: l["blocks"][1]["buttons"][0].update(action={"type": "navigate"}), "requires 'screen'"),
    (lambda l: l["blocks"][1]["buttons"][0].update(action={"type": "callback", "name": "rm_rf"}), "callback"),
    (lambda l: l["blocks"][1]["buttons"].append({"id": "btn_tags", "text": "dup"}), "duplicate button ids"),
    (lambda l: l["blocks"].append({"id": "header", "type": "divider"}), "duplicate block ids"),
    (lambda l: l["blocks"].append({"id": "l", "type": "bookmark_list"}), "requires 'source'"),
    (lambda l: l["blocks"].append({"id": "l", "type": "tag_list", "source": {"type": "recent"}}), "source type 'tags'"),
    (lambda l: l["blocks"][0].update(boost_on="shoes"), "boost_on"),
    (lambda l: l.update(blocks=[]), "at least 1"),
])
def test_invalid_layouts_rejected(client, mutate, fragment):
    b = body()
    mutate(b["layout"])
    r = client.post("/api/v1/admin/screens", json=b)
    assert r.status_code == 422, r.text
    assert fragment in r.text


def test_invalid_name_rejected(client):
    assert client.post("/api/v1/admin/screens", json=body(name="Bad Name!")).status_code == 422


def test_validate_endpoint_reports_without_storing(client, db):
    ok = client.post("/api/v1/admin/screens/validate", json=body()).json()
    assert ok["valid"] is True and any("tag_filter" in w for w in ok["warnings"])
    b = body()
    b["layout"]["blocks"][0]["type"] = "nope"
    bad = client.post("/api/v1/admin/screens/validate", json=b).json()
    assert bad["valid"] is False and bad["errors"]
    assert db.ui_screens.count_documents({}) == 0


GO_SCREENS = os.path.join(os.path.dirname(__file__), "..", "..", "go-core-service", "internal", "seed", "screens", "*.json")


@pytest.mark.skipif(not glob.glob(GO_SCREENS), reason="Go seed files not available (e.g. inside Docker build)")
def test_contract_go_seed_screens_validate_against_admin_schema():
    """Межсервисный контракт: каждый экран по умолчанию из сервиса на Go должен быть корректным документом админки."""
    files = glob.glob(GO_SCREENS)
    assert len(files) == 4
    for f in files:
        doc = json.load(open(f))
        ScreenCreate.model_validate({"name": doc["name"], "layout": doc["layout"], "description": doc.get("description", "")})
