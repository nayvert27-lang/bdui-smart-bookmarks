"""Модели Pydantic для документов экранов BDUI. Это контракт с рендерером на Go:
всё, что проходит здесь проверку, сервис на Go сможет отрисовать (а опечатки вроде
``show_ff`` отклоняются, а не молча игнорируются)."""
import re
from datetime import datetime
from typing import Any, Dict, List, Literal, Optional

from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator

ID_RE = re.compile(r"^[a-z0-9][a-z0-9_\-]{0,63}$")
KNOWN_CONDITIONS = {
    "has_bookmarks", "no_bookmarks", "has_unread", "has_notes", "has_query", "has_tag",
    "bookmark_unread", "bookmark_read", "bookmark_has_url",
}
KNOWN_CALLBACKS = {"mark_read", "mark_unread", "delete"}
PROMPT_MODES = {"search", "note"}
BOOST_KEYS = {"unread", "audio_notes"}


class Strict(BaseModel):
    model_config = ConfigDict(extra="forbid")


def _check_condition(v: Optional[str]) -> Optional[str]:
    if v is None or v == "":
        return None
    if v.lstrip("!") not in KNOWN_CONDITIONS:
        raise ValueError("unknown condition %r (known: %s)" % (v, ", ".join(sorted(KNOWN_CONDITIONS))))
    return v


class Action(Strict):
    type: Literal["navigate", "url", "callback", "prompt"]
    screen: Optional[str] = None
    url: Optional[str] = None
    name: Optional[str] = None
    mode: Optional[str] = None
    text: Optional[str] = None
    params: Optional[Dict[str, str]] = None
    then: Optional["Action"] = None

    @model_validator(mode="after")
    def _per_type(self):
        if self.type == "navigate" and not self.screen:
            raise ValueError("navigate action requires 'screen'")
        if self.type == "url" and not self.url:
            raise ValueError("url action requires 'url'")
        if self.type == "callback":
            if self.name not in KNOWN_CALLBACKS:
                raise ValueError("callback 'name' must be one of %s" % sorted(KNOWN_CALLBACKS))
        if self.type == "prompt" and self.mode not in PROMPT_MODES:
            raise ValueError("prompt 'mode' must be one of %s" % sorted(PROMPT_MODES))
        return self


class Button(Strict):
    id: str
    text: str = Field(min_length=1, max_length=64)
    action: Optional[Action] = None
    show_if: Optional[str] = None

    @field_validator("id")
    @classmethod
    def _id_ok(cls, v):
        return _valid_id(v)

    @field_validator("show_if")
    @classmethod
    def _cond_ok(cls, v):
        return _check_condition(v)


def _valid_id(v: str) -> str:
    if not ID_RE.match(v):
        raise ValueError("id must match %s" % ID_RE.pattern)
    return v


class Source(Strict):
    type: Literal["recent", "unread", "notes", "auto", "tags"]
    limit: Optional[int] = Field(default=None, ge=1, le=50)


class Block(Strict):
    id: str
    type: Literal["text", "button_grid", "bookmark_list", "tag_list", "group", "divider"]
    text: Optional[str] = None
    columns: Optional[int] = Field(default=None, ge=1, le=4)
    buttons: Optional[List[Button]] = None
    children: Optional[List["Block"]] = None
    source: Optional[Source] = None
    item_text: Optional[str] = None
    item_action: Optional[Action] = None
    empty: Optional[str] = None
    show_if: Optional[str] = None
    boost_on: Optional[str] = None
    pinned: Optional[bool] = None

    @field_validator("id")
    @classmethod
    def _id_ok(cls, v):
        return _valid_id(v)

    @field_validator("show_if")
    @classmethod
    def _cond_ok(cls, v):
        return _check_condition(v)

    @field_validator("boost_on")
    @classmethod
    def _boost(cls, v):
        if v is not None and v not in BOOST_KEYS:
            raise ValueError("boost_on must be one of %s" % sorted(BOOST_KEYS))
        return v

    @model_validator(mode="after")
    def _per_type(self):
        t = self.type
        if t == "text" and not self.text:
            raise ValueError("text block requires 'text'")
        if t == "button_grid" and not self.buttons:
            raise ValueError("button_grid block requires at least one button")
        if t == "group" and not self.children:
            raise ValueError("group block requires 'children'")
        if t in ("bookmark_list", "tag_list") and self.source is None:
            raise ValueError("%s block requires 'source'" % t)
        if t == "bookmark_list" and self.source and self.source.type == "tags":
            raise ValueError("bookmark_list cannot use source type 'tags'")
        if t == "tag_list" and self.source and self.source.type != "tags":
            raise ValueError("tag_list requires source type 'tags'")
        return self


class Layout(Strict):
    parse_mode: Optional[Literal["HTML"]] = None
    blocks: List[Block] = Field(min_length=1)

    @model_validator(mode="after")
    def _unique_ids(self):
        block_ids: List[str] = []
        button_ids: List[str] = []

        def walk(blocks: List[Block]):
            for b in blocks:
                block_ids.append(b.id)
                button_ids.extend(x.id for x in (b.buttons or []))
                walk(b.children or [])

        walk(self.blocks)
        for label, ids in (("block", block_ids), ("button", button_ids)):
            dup = sorted({i for i in ids if ids.count(i) > 1})
            if dup:
                raise ValueError("duplicate %s ids: %s" % (label, dup))
        return self

    def navigate_targets(self) -> List[str]:
        out: List[str] = []

        def act(a: Optional[Action]):
            while a is not None:
                if a.type == "navigate" and a.screen and "{{" not in a.screen:
                    out.append(a.screen)
                a = a.then

        def walk(blocks: List[Block]):
            for b in blocks:
                act(b.item_action)
                for x in b.buttons or []:
                    act(x.action)
                walk(b.children or [])

        walk(self.blocks)
        return sorted(set(out))


NAME_RE = r"^[a-z][a-z0-9_]{0,47}$"
VARIANT_RE = r"^[A-Za-z0-9_\-]{1,24}$"


class ScreenCreate(Strict):
    name: str = Field(pattern=NAME_RE, examples=["main_menu"])
    variant: str = Field(default="default", pattern=VARIANT_RE)
    description: str = ""
    status: Literal["draft", "published"] = "published"
    layout: Layout
    created_by: str = "admin"


class ScreenUpdate(Strict):
    description: Optional[str] = None
    status: Literal["draft", "published"] = "published"
    layout: Layout
    created_by: str = "admin"


class ScreenDoc(BaseModel):
    name: str
    version: int
    variant: str
    status: str
    description: str = ""
    layout: Dict[str, Any]
    created_by: str = ""
    created_at: datetime
    updated_at: datetime


class ScreenSummary(BaseModel):
    name: str
    variant: str
    latest_version: int
    published_version: Optional[int] = None
    status: str
    description: str = ""
    updated_at: datetime


class ValidationReport(BaseModel):
    valid: bool
    errors: List[str] = []
    warnings: List[str] = []
