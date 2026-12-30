#!/usr/bin/env python3
"""Fail when a GUI catalog is missing a source key, or its translation is empty.

Checked locales: fr, es, ar, hi, ru, zh. A translation that equals the source
is allowed. TUI catalogs are checked by internal/i18n/i18n_test.go, not here.

Android includes plurals in strings.xml. iOS includes InfoPlist.xcstrings.
macOS includes Localizable.stringsdict. GNOME is read from the strings the
source marks, not from the .pot file. A fuzzy gettext entry counts as missing.
KDE needs a text in the context of the class that shows it. A Windows key that
the code uses must exist.

Usage: python3 scripts/check-catalogs.py
"""

from __future__ import annotations

import json
import plistlib
import re
import sys
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

# CLDR categories each locale actually selects. Chinese has no singular.
PLURAL = {
    "fr": ("one", "other"),
    "es": ("one", "other"),
    "ar": ("zero", "one", "two", "few", "many", "other"),
    "hi": ("one", "other"),
    "ru": ("one", "few", "many", "other"),
    "zh": ("other",),
}
# Qt / gettext numerus counts for the same locales.
NPLURALS = {"fr": 2, "es": 2, "ar": 6, "hi": 2, "ru": 3, "zh": 1}

ANDROID_DIRS = {
    "fr": "values-fr",
    "es": "values-es",
    "ar": "values-ar",
    "hi": "values-hi",
    "ru": "values-ru",
    "zh": "values-zh-rCN",
}
MAC_DIRS = {
    "fr": "fr.lproj",
    "es": "es.lproj",
    "ar": "ar.lproj",
    "hi": "hi.lproj",
    "ru": "ru.lproj",
    "zh": "zh-Hans.lproj",
}
IOS_LANGS = {
    "fr": "fr",
    "es": "es",
    "ar": "ar",
    "hi": "hi",
    "ru": "ru",
    "zh": "zh-Hans",
}
GNOME_PO = {
    "fr": "fr.po",
    "es": "es.po",
    "ar": "ar.po",
    "hi": "hi.po",
    "ru": "ru.po",
    "zh": "zh_CN.po",
}
KDE_TS = {
    "fr": "opendeezer_fr.ts",
    "es": "opendeezer_es.ts",
    "ar": "opendeezer_ar.ts",
    "hi": "opendeezer_hi.ts",
    "ru": "opendeezer_ru.ts",
    "zh": "opendeezer_zh_CN.ts",
}
WIN_DIRS = {
    "fr": "fr-FR",
    "es": "es-ES",
    "ar": "ar-SA",
    "hi": "hi-IN",
    "ru": "ru-RU",
    "zh": "zh-CN",
}

DESKTOP_KEYS = ("Name", "GenericName", "Comment", "Keywords")
# GLib preset keywords this tree uses. C_:1c,2 and NC_:1c,2 are accepted so a
# later context marker is not silently skipped.
C_KEYWORDS = {"_", "N_", "gettext", "ngettext", "C_", "NC_"}
CPP_SOURCE_FIRST = {"tr", "QT_TR_NOOP"}
CPP_SOURCE_SECOND = {"translate", "QT_TRANSLATE_NOOP"}


class ParseError(Exception):
    pass


def local_name(tag: str) -> str:
    return tag.rsplit("}", 1)[-1]


def blank(value: str | None) -> bool:
    return value is None or value.strip() == ""


def show(text: str, limit: int = 80) -> str:
    one = text.replace("\n", "\\n")
    if len(one) > limit:
        return one[: limit - 1] + "…"
    return one


# --- C / C++ gettext and Qt string extraction -------------------------------

def _unescape_c(body: str) -> str:
    out: list[str] = []
    i = 0
    while i < len(body):
        if body[i] != "\\":
            out.append(body[i])
            i += 1
            continue
        if i + 1 >= len(body):
            raise ParseError("truncated escape")
        n = body[i + 1]
        simple = {
            "n": "\n",
            "t": "\t",
            "r": "\r",
            "a": "\a",
            "b": "\b",
            "f": "\f",
            "v": "\v",
            '"': '"',
            "'": "'",
            "\\": "\\",
            "?": "?",
        }
        if n in simple:
            out.append(simple[n])
            i += 2
            continue
        if n in "01234567":
            j = i + 1
            octal = ""
            while j < len(body) and j < i + 4 and body[j] in "01234567":
                octal += body[j]
                j += 1
            out.append(chr(int(octal, 8)))
            i = j
            continue
        if n == "x":
            j = i + 2
            hexes = ""
            while j < len(body) and body[j] in "0123456789abcdefABCDEF":
                hexes += body[j]
                j += 1
            if not hexes:
                raise ParseError("bad hex escape")
            out.append(chr(int(hexes, 16)))
            i = j
            continue
        # An unknown escape keeps the escaped character, matching xgettext.
        out.append(n)
        i += 2
    return "".join(out)


def _skip_ws_comments(src: str, i: int) -> int:
    n = len(src)
    while i < n:
        if src[i] in " \t\r\n":
            i += 1
            continue
        if src.startswith("//", i):
            nl = src.find("\n", i)
            i = n if nl < 0 else nl + 1
            continue
        if src.startswith("/*", i):
            end = src.find("*/", i + 2)
            if end < 0:
                raise ParseError("unterminated comment")
            i = end + 2
            continue
        break
    return i


def _read_c_string(src: str, i: int) -> tuple[str, int]:
    """Read one quoted C string starting at i. Returns the decoded text."""
    if i >= len(src) or src[i] != '"':
        raise ParseError("expected string")
    i += 1
    n = len(src)
    body: list[str] = []
    while i < n:
        c = src[i]
        if c == '"':
            return _unescape_c("".join(body)), i + 1
        if c == "\\":
            if i + 1 >= n:
                raise ParseError("truncated escape")
            body.append("\\")
            body.append(src[i + 1])
            i += 2
            continue
        if c == "\n":
            raise ParseError("newline in string")
        body.append(c)
        i += 1
    raise ParseError("unterminated string")


def _read_concat(src: str, i: int) -> tuple[str, int]:
    parts: list[str] = []
    while True:
        text, i = _read_c_string(src, i)
        parts.append(text)
        j = _skip_ws_comments(src, i)
        if j < len(src) and src[j] == '"':
            i = j
            continue
        return "".join(parts), i


def _skip_expr(src: str, i: int) -> int:
    """Stop just before a comma or ')' that closes the current argument."""
    n = len(src)
    paren = brace = brack = 0
    while i < n:
        i = _skip_ws_comments(src, i)
        if i >= n:
            return i
        c = src[i]
        if c == '"':
            _, i = _read_concat(src, i)
            continue
        if c == "'":
            i += 1
            if i < n and src[i] == "\\":
                i += 2
            elif i < n:
                i += 1
            if i < n and src[i] == "'":
                i += 1
            continue
        if c == "(":
            paren += 1
        elif c == ")":
            if paren == 0 and brace == 0 and brack == 0:
                return i
            paren -= 1
        elif c == "{":
            brace += 1
        elif c == "}":
            if brace == 0 and paren == 0 and brack == 0:
                return i
            brace -= 1
        elif c == "[":
            brack += 1
        elif c == "]":
            brack -= 1
        elif c == "," and paren == 0 and brace == 0 and brack == 0:
            return i
        i += 1
    return i


def _parse_args(src: str, i: int) -> tuple[list[str | None], int]:
    """i points at '('. Returns args; a non-string argument is None."""
    if src[i] != "(":
        raise ParseError("expected '('")
    i += 1
    args: list[str | None] = []
    while True:
        i = _skip_ws_comments(src, i)
        if i >= len(src):
            raise ParseError("unterminated call")
        if src[i] == ")":
            return args, i + 1
        if src[i] == '"':
            text, i = _read_concat(src, i)
            args.append(text)
        else:
            i = _skip_expr(src, i)
            args.append(None)
        i = _skip_ws_comments(src, i)
        if i < len(src) and src[i] == ",":
            i += 1
            continue
        if i < len(src) and src[i] == ")":
            return args, i + 1
        raise ParseError("expected ',' or ')' in call")


def extract_marked(src: str, keywords: set[str]) -> list[tuple[str, list[str | None]]]:
    """Return (identifier, args) for each call of a keyword."""
    found: list[tuple[str, list[str | None]]] = []
    i = 0
    n = len(src)
    while i < n:
        if src.startswith("//", i):
            nl = src.find("\n", i)
            i = n if nl < 0 else nl + 1
            continue
        if src.startswith("/*", i):
            end = src.find("*/", i + 2)
            if end < 0:
                raise ParseError("unterminated comment")
            i = end + 2
            continue
        c = src[i]
        if c == '"':
            _, i = _read_concat(src, i)
            continue
        if c == "'":
            i += 1
            continue
        if c.isalpha() or c == "_":
            j = i + 1
            while j < n and (src[j].isalnum() or src[j] == "_"):
                j += 1
            ident = src[i:j]
            if ident in keywords:
                k = _skip_ws_comments(src, j)
                if k < n and src[k] == "(":
                    args, i = _parse_args(src, k)
                    found.append((ident, args))
                    continue
            i = j
            continue
        i += 1
    return found


def c_messages(src: str) -> list[tuple[str, str | None]]:
    """(singular, plural or None) from a GNOME C file."""
    out: list[tuple[str, str | None]] = []
    for ident, args in extract_marked(src, C_KEYWORDS):
        if ident in ("_", "N_", "gettext"):
            if args and isinstance(args[0], str) and args[0] != "":
                out.append((args[0], None))
        elif ident == "ngettext":
            if (
                len(args) >= 2
                and isinstance(args[0], str)
                and isinstance(args[1], str)
                and args[0] != ""
            ):
                out.append((args[0], args[1]))
        elif ident == "C_":
            # C_("context", "text")
            if len(args) >= 2 and isinstance(args[1], str) and args[1] != "":
                out.append((args[1], None))
        elif ident == "NC_":
            if len(args) >= 3 and isinstance(args[1], str) and isinstance(args[2], str):
                out.append((args[1], args[2]))
    return out


def cpp_messages(src: str) -> list[str]:
    out: list[str] = []
    keys = CPP_SOURCE_FIRST | CPP_SOURCE_SECOND
    for ident, args in extract_marked(src, keys):
        if ident in CPP_SOURCE_FIRST:
            if args and isinstance(args[0], str) and args[0] != "":
                out.append(args[0])
        elif len(args) >= 2 and isinstance(args[1], str) and args[1] != "":
            out.append(args[1])
    return out


def cpp_contexts(src: str) -> set[tuple[str, str]]:
    """(context, source): the class a marked string belongs to, as lupdate sees it."""
    src = re.sub(r"\b(\w+)::tr\(", r'translate("\1", ', src)
    # A definition or a class starts at the left margin.
    starts = [
        (m.start(), m.group(1) or m.group(2))
        for m in re.finditer(r"^(?:(?:class|struct) (\w+)|(?!\s)[\w:<>,*& ]*?\b(\w+)::~?\w+\()", src, re.M)
    ]
    out: set[tuple[str, str]] = set()
    for (start, name), (end, _) in zip(starts, starts[1:] + [(len(src), "")]):
        for ident, args in extract_marked(src[start:end], CPP_SOURCE_FIRST | CPP_SOURCE_SECOND):
            if ident in CPP_SOURCE_FIRST:
                args = [name, *args]
            if len(args) >= 2 and args[0] and args[1]:
                out.add((args[0], args[1]))
    return out


def desktop_messages(text: str) -> list[str]:
    out: list[str] = []
    for line in text.splitlines():
        line = line.strip()
        if not line or line.startswith("#") or line.startswith("["):
            continue
        key, sep, value = line.partition("=")
        if sep and key in DESKTOP_KEYS and value != "":
            out.append(value)
    return out


# --- gettext po -------------------------------------------------------------

def _unquote_po(token: str) -> str:
    token = token.strip()
    if len(token) < 2 or token[0] != '"' or token[-1] != '"':
        raise ParseError(f"bad po string {token!r}")
    return _unescape_c(token[1:-1])


class PoEntry:
    def __init__(self) -> None:
        self.msgid = ""
        self.msgid_plural: str | None = None
        self.msgstr: dict[int, str] = {}
        self.fuzzy = False
        self.header = False


def parse_po(text: str) -> list[PoEntry]:
    entries: list[PoEntry] = []
    cur: PoEntry | None = None
    field: tuple[str, int] | None = None  # ("id"|"plural"|"str", index)

    def finish() -> None:
        nonlocal cur, field
        if cur is not None and not cur.header:
            entries.append(cur)
        cur = None
        field = None

    for raw in text.splitlines():
        line = raw.rstrip("\n")
        if line.startswith("#~"):
            # Obsolete. Drop the entry we might have started and skip.
            cur = None
            field = None
            continue
        if line.startswith("#"):
            if cur is None:
                cur = PoEntry()
            if line.startswith("#,"):
                flags = [p.strip() for p in line[2:].split(",")]
                if "fuzzy" in flags:
                    cur.fuzzy = True
            continue
        if line.strip() == "":
            finish()
            continue
        if line.startswith("msgid_plural "):
            if cur is None:
                cur = PoEntry()
            cur.msgid_plural = _unquote_po(line[len("msgid_plural ") :])
            field = ("plural", 0)
            continue
        if line.startswith("msgid "):
            if cur is None:
                cur = PoEntry()
            cur.msgid = _unquote_po(line[len("msgid ") :])
            if cur.msgid == "" and not cur.msgstr:
                cur.header = True
            field = ("id", 0)
            continue
        if line.startswith("msgstr["):
            if cur is None:
                cur = PoEntry()
            bracket, _, rest = line.partition("]")
            idx = int(bracket[len("msgstr[") :])
            cur.msgstr[idx] = _unquote_po(rest.strip())
            field = ("str", idx)
            continue
        if line.startswith("msgstr "):
            if cur is None:
                cur = PoEntry()
            cur.msgstr[0] = _unquote_po(line[len("msgstr ") :])
            field = ("str", 0)
            continue
        if line.startswith('"') and field is not None and cur is not None:
            extra = _unquote_po(line)
            kind, idx = field
            if kind == "id":
                cur.msgid += extra
                if cur.msgid == "" and cur.header:
                    pass
                elif cur.msgid != "":
                    cur.header = False
            elif kind == "plural":
                if cur.msgid_plural is None:
                    cur.msgid_plural = extra
                else:
                    cur.msgid_plural += extra
            else:
                cur.msgstr[idx] = cur.msgstr.get(idx, "") + extra
            continue
        raise ParseError(f"bad po line: {line}")
    finish()
    return entries


def po_header_nplurals(text: str) -> int | None:
    """Read nplurals from the header. The value sits inside a quoted line."""
    start = text.find("Plural-Forms:")
    if start < 0:
        return None
    end = text.find("\n\n", start)
    chunk = text[start:] if end < 0 else text[start:end]
    joined = chunk.replace('"\n"', "")
    mark = "nplurals="
    idx = joined.find(mark)
    if idx < 0:
        return None
    digits = []
    for ch in joined[idx + len(mark) :]:
        if ch.isdigit():
            digits.append(ch)
        else:
            break
    if not digits:
        return None
    return int("".join(digits))


# --- XML helpers ------------------------------------------------------------

def xml_text(el: ET.Element) -> str:
    return "".join(el.itertext())


def android_catalog(path: Path) -> tuple[dict[str, str], dict[str, dict[str, str]]]:
    root = ET.parse(path).getroot()
    strings: dict[str, str] = {}
    plurals: dict[str, dict[str, str]] = {}
    for el in root:
        name = local_name(el.tag)
        if el.attrib.get("translatable") == "false":
            continue
        key = el.attrib.get("name")
        if not key:
            continue
        if name == "string":
            strings[key] = xml_text(el)
        elif name == "plurals":
            forms: dict[str, str] = {}
            for item in el:
                if local_name(item.tag) != "item":
                    continue
                qty = item.attrib.get("quantity", "")
                forms[qty] = xml_text(item)
            plurals[key] = forms
    return strings, plurals


def kde_messages(path: Path) -> dict[str, list[str]]:
    """source -> translation forms. Numerus messages keep every numerusform."""
    root = ET.parse(path).getroot()
    out: dict[str, list[str]] = {}
    for msg in root.iter():
        if local_name(msg.tag) != "message":
            continue
        if msg.attrib.get("type") in ("obsolete", "vanished"):
            continue
        source = ""
        forms: list[str] = []
        numerus = msg.attrib.get("numerus") == "yes"
        for child in msg:
            tag = local_name(child.tag)
            if tag == "source":
                source = xml_text(child)
            elif tag == "translation":
                if numerus:
                    for form in child:
                        if local_name(form.tag) == "numerusform":
                            forms.append(xml_text(form))
                else:
                    forms.append(xml_text(child))
        if source == "":
            continue
        # A source can appear twice (same English, two contexts). Keep the
        # first. The completeness check requires every copy's forms non-empty,
        # so a later empty copy must not be hidden. Store a sentinel if any
        # copy is empty by joining with a check below.
        prev = out.get(source)
        if prev is None:
            out[source] = forms
        elif any(blank(f) for f in forms) or len(forms) < len(prev):
            out[source] = forms
    return out


def kde_translated(path: Path) -> set[tuple[str, str]]:
    """(context, source) of every finished message."""
    return {
        (ctx.findtext("name") or "", msg.findtext("source") or "")
        for ctx in ET.parse(path).getroot().iter("context")
        for msg in ctx.iter("message")
        if (tr := msg.find("translation")) is not None and tr.get("type") is None
    }


def resw_strings(path: Path) -> dict[str, str]:
    root = ET.parse(path).getroot()
    out: dict[str, str] = {}
    for el in root.iter():
        if local_name(el.tag) != "data":
            continue
        name = el.attrib.get("name")
        if not name:
            continue
        value = ""
        for child in el:
            if local_name(child.tag) == "value":
                value = xml_text(child)
                break
        out[name] = value
    return out


# --- Apple -------------------------------------------------------------------

def _read_apple_string(text: str, i: int) -> tuple[str, int]:
    if i >= len(text) or text[i] != '"':
        raise ParseError("expected Apple string")
    i += 1
    body: list[str] = []
    n = len(text)
    while i < n:
        c = text[i]
        if c == '"':
            return "".join(body), i + 1
        if c == "\\":
            if i + 1 >= n:
                raise ParseError("truncated Apple escape")
            nch = text[i + 1]
            simple = {"n": "\n", "r": "\r", "t": "\t", '"': '"', "\\": "\\", "'": "'"}
            if nch in simple:
                body.append(simple[nch])
                i += 2
                continue
            if nch in "Uu" and i + 6 <= n:
                hexes = text[i + 2 : i + 6]
                body.append(chr(int(hexes, 16)))
                i += 6
                continue
            body.append(nch)
            i += 2
            continue
        body.append(c)
        i += 1
    raise ParseError("unterminated Apple string")


def parse_strings(text: str) -> dict[str, str]:
    if text.startswith("\ufeff"):
        text = text[1:]
    out: dict[str, str] = {}
    i = 0
    n = len(text)
    while True:
        i = _skip_ws_comments(text, i)
        if i >= n:
            return out
        key, i = _read_apple_string(text, i)
        i = _skip_ws_comments(text, i)
        if i >= n or text[i] != "=":
            raise ParseError(f"expected '=' after {key!r}")
        i = _skip_ws_comments(text, i + 1)
        val, i = _read_apple_string(text, i)
        i = _skip_ws_comments(text, i)
        if i >= n or text[i] != ";":
            raise ParseError(f"expected ';' after {key!r}")
        i += 1
        out[key] = val


def stringsdict_plurals(path: Path) -> dict[str, dict[str, str]]:
    with path.open("rb") as fh:
        data = plistlib.load(fh)
    out: dict[str, dict[str, str]] = {}
    if not isinstance(data, dict):
        raise ParseError(f"{path} is not a dict")
    for key, spec in data.items():
        forms: dict[str, str] = {}
        _collect_plural_forms(spec, forms)
        out[str(key)] = forms
    return out


def _collect_plural_forms(node: object, forms: dict[str, str]) -> None:
    if not isinstance(node, dict):
        return
    if node.get("NSStringFormatSpecTypeKey") == "NSStringPluralRuleType":
        for cat in ("zero", "one", "two", "few", "many", "other"):
            if cat in node and isinstance(node[cat], str):
                forms[cat] = node[cat]
        return
    for value in node.values():
        _collect_plural_forms(value, forms)


# --- checks ------------------------------------------------------------------

def check_android(errors: list[str]) -> None:
    base = ROOT / "gui/android/app/src/main/res"
    src_strings, src_plurals = android_catalog(base / "values" / "strings.xml")
    for lang, folder in ANDROID_DIRS.items():
        path = base / folder / "strings.xml"
        if not path.is_file():
            errors.append(f"android {folder}: catalog missing")
            continue
        strings, plurals = android_catalog(path)
        label = f"android {folder}"
        for key in src_strings:
            if key not in strings:
                errors.append(f"{label}: missing {key}")
            elif blank(strings[key]):
                errors.append(f"{label}: empty {key}")
        for key in src_plurals:
            if key not in plurals:
                errors.append(f"{label}: missing plural {key}")
                continue
            got = plurals[key]
            for qty, text in got.items():
                if blank(text):
                    errors.append(f"{label}: empty plural {key}/{qty}")
            for qty in PLURAL[lang]:
                if qty not in got:
                    errors.append(f"{label}: missing plural {key}/{qty}")


def plural_translation_gap(
    source_is_plural: bool,
    forms: dict | None,
    categories: tuple[str, ...],
    flat: str | None,
) -> str | None:
    """'missing' or 'empty' when a plural source has no usable forms.

    A dict of forms is checked by the caller, one category at a time. A
    one-category locale may store that single form as a plain string.
    Chinese does. A locale that selects more than one category may not.
    """
    if forms is not None or not source_is_plural:
        return None
    if categories == ("other",):
        if not isinstance(flat, str) or blank(flat):
            return "empty"
        return None
    return "missing"


def _xc_plural(loc: object) -> dict | None:
    if not isinstance(loc, dict):
        return None
    variations = loc.get("variations")
    if not isinstance(variations, dict):
        return None
    plural = variations.get("plural")
    if isinstance(plural, dict):
        return plural
    return None


def _xc_flat(loc: object) -> str | None:
    if not isinstance(loc, dict):
        return None
    unit = loc.get("stringUnit")
    if isinstance(unit, dict) and isinstance(unit.get("value"), str):
        return unit["value"]
    return None


def _ios_units(node: object, acc: list[str | None]) -> None:
    if isinstance(node, dict):
        unit = node.get("stringUnit")
        if isinstance(unit, dict):
            acc.append(unit.get("value") if isinstance(unit.get("value"), str) else None)
        for value in node.values():
            _ios_units(value, acc)
    elif isinstance(node, list):
        for value in node:
            _ios_units(value, acc)


def _check_xcstrings(path: Path, errors: list[str]) -> None:
    data = json.loads(path.read_text(encoding="utf-8"))
    strings = data.get("strings") or {}
    label = str(path.relative_to(ROOT))
    for key, spec in strings.items():
        if not isinstance(spec, dict):
            continue
        if spec.get("extractionState") == "stale":
            continue
        locs = spec.get("localizations") or {}
        en_plural = _xc_plural(locs.get("en")) is not None
        for lang, code in IOS_LANGS.items():
            loc = locs.get(code)
            where = f"ios {label} [{code}]"
            if not isinstance(loc, dict):
                errors.append(f"{where}: missing {show(key)}")
                continue
            plural = _xc_plural(loc)
            gap = plural_translation_gap(
                en_plural, plural, PLURAL[lang], _xc_flat(loc)
            )
            if gap == "missing":
                errors.append(f"{where}: missing plural {show(key)}")
                continue
            if gap == "empty":
                errors.append(f"{where}: empty plural {show(key)}/other")
                continue
            if isinstance(plural, dict):
                for cat in PLURAL[lang]:
                    form = plural.get(cat)
                    value = None
                    if isinstance(form, dict):
                        unit = form.get("stringUnit") or {}
                        if isinstance(unit, dict):
                            value = unit.get("value")
                    if not isinstance(value, str) or blank(value):
                        errors.append(f"{where}: empty plural {show(key)}/{cat}")
                for cat, form in plural.items():
                    if not isinstance(form, dict):
                        continue
                    unit = form.get("stringUnit") or {}
                    value = unit.get("value") if isinstance(unit, dict) else None
                    if not isinstance(value, str) or blank(value):
                        errors.append(f"{where}: empty plural {show(key)}/{cat}")
                continue
            units: list[str | None] = []
            _ios_units(loc, units)
            if not units:
                errors.append(f"{where}: empty {show(key)}")
            for value in units:
                if not isinstance(value, str) or blank(value):
                    errors.append(f"{where}: empty {show(key)}")
                    break


def check_ios(errors: list[str]) -> None:
    res = ROOT / "gui/ios/Resources"
    for name in ("Localizable.xcstrings", "InfoPlist.xcstrings"):
        path = res / name
        if not path.is_file():
            errors.append(f"ios {name}: catalog missing")
            continue
        _check_xcstrings(path, errors)


def check_macos(errors: list[str]) -> None:
    res = ROOT / "gui/macos/Sources/OpenDeezer/Resources"
    en_path = res / "en.lproj" / "Localizable.strings"
    en = parse_strings(en_path.read_text(encoding="utf-8"))
    en_plural_path = res / "en.lproj" / "Localizable.stringsdict"
    en_plurals = stringsdict_plurals(en_plural_path)
    for lang, folder in MAC_DIRS.items():
        strings_path = res / folder / "Localizable.strings"
        dict_path = res / folder / "Localizable.stringsdict"
        label = f"macos {folder}"
        if not strings_path.is_file():
            errors.append(f"{label}: Localizable.strings missing")
        else:
            got = parse_strings(strings_path.read_text(encoding="utf-8"))
            for key in en:
                if key not in got:
                    errors.append(f"{label}: missing {show(key)}")
                elif blank(got[key]):
                    errors.append(f"{label}: empty {show(key)}")
        if not dict_path.is_file():
            errors.append(f"{label}: Localizable.stringsdict missing")
            continue
        got_p = stringsdict_plurals(dict_path)
        for key, _forms in en_plurals.items():
            if key not in got_p:
                errors.append(f"{label}: missing plural {show(key)}")
                continue
            translated = got_p[key]
            for cat, text in translated.items():
                if blank(text):
                    errors.append(f"{label}: empty plural {show(key)}/{cat}")
            # A locale needs the categories it actually selects. Chinese has
            # no singular, so it is not required to repeat "one".
            for cat in PLURAL[lang]:
                if cat not in translated:
                    errors.append(f"{label}: missing plural {show(key)}/{cat}")


def gnome_sources() -> list[tuple[str, str | None]]:
    po_dir = ROOT / "gui/gnome/po"
    potfiles = (po_dir / "POTFILES").read_text(encoding="utf-8")
    found: list[tuple[str, str | None]] = []
    gnome = ROOT / "gui/gnome"
    for raw in potfiles.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        path = gnome / line
        if not path.is_file():
            raise ParseError(f"POTFILES entry missing: {line}")
        text = path.read_text(encoding="utf-8")
        if path.name.endswith(".desktop.in") or path.name.endswith(".desktop"):
            for msg in desktop_messages(text):
                found.append((msg, None))
        else:
            found.extend(c_messages(text))
    # Stable unique.
    seen: set[tuple[str, str | None]] = set()
    out: list[tuple[str, str | None]] = []
    for item in found:
        if item not in seen:
            seen.add(item)
            out.append(item)
    return out


def check_gnome(errors: list[str]) -> None:
    try:
        messages = gnome_sources()
    except ParseError as exc:
        errors.append(f"gnome source: {exc}")
        return
    po_dir = ROOT / "gui/gnome/po"
    for lang, name in GNOME_PO.items():
        path = po_dir / name
        label = f"gnome {name}"
        if not path.is_file():
            errors.append(f"{label}: catalog missing")
            continue
        text = path.read_text(encoding="utf-8")
        try:
            entries = parse_po(text)
        except ParseError as exc:
            errors.append(f"{label}: {exc}")
            continue
        nplurals = po_header_nplurals(text)
        if nplurals != NPLURALS[lang]:
            errors.append(
                f"{label}: Plural-Forms nplurals={nplurals}, want {NPLURALS[lang]}"
            )
        singular: dict[str, PoEntry] = {}
        plural: dict[tuple[str, str], PoEntry] = {}
        seen: set[str] = set()
        for entry in entries:
            if entry.msgid in seen:  # msgfmt refuses the whole file
                errors.append(f"{label}: twice {show(entry.msgid)}")
            seen.add(entry.msgid)
            if entry.msgid_plural is not None:
                plural[(entry.msgid, entry.msgid_plural)] = entry
            else:
                singular[entry.msgid] = entry
        for msgid, msgid_plural in messages:
            if msgid_plural is None:
                entry = singular.get(msgid)
                if entry is None:
                    errors.append(f"{label}: missing {show(msgid)}")
                    continue
                if entry.fuzzy:
                    errors.append(f"{label}: fuzzy {show(msgid)}")
                    continue
                if blank(entry.msgstr.get(0)):
                    errors.append(f"{label}: empty {show(msgid)}")
                continue
            entry = plural.get((msgid, msgid_plural))
            if entry is None:
                errors.append(f"{label}: missing plural {show(msgid)}")
                continue
            if entry.fuzzy:
                errors.append(f"{label}: fuzzy plural {show(msgid)}")
                continue
            want = nplurals if nplurals is not None else NPLURALS[lang]
            for idx in range(want):
                if blank(entry.msgstr.get(idx)):
                    errors.append(f"{label}: empty plural {show(msgid)} [{idx}]")


def check_kde(errors: list[str]) -> None:
    src_dir = ROOT / "gui/kde/src"
    marked: set[str] = set()
    shown: set[tuple[str, str]] = set()
    try:
        for path in sorted(src_dir.glob("*.cpp")) + sorted(src_dir.glob("*.h")):
            text = path.read_text(encoding="utf-8")
            marked.update(cpp_messages(text))
            shown |= cpp_contexts(text)
    except ParseError as exc:
        errors.append(f"kde source: {exc}")
        return
    i18n = ROOT / "gui/kde/i18n"
    for lang, name in KDE_TS.items():
        path = i18n / name
        label = f"kde {name}"
        if not path.is_file():
            errors.append(f"{label}: catalog missing")
            continue
        messages = kde_messages(path)
        want = NPLURALS[lang]
        for source in sorted(marked):
            forms = messages.get(source)
            if forms is None:
                errors.append(f"{label}: missing {show(source)}")
                continue
            if not forms:
                errors.append(f"{label}: empty {show(source)}")
                continue
            # Numerus entries carry one form per plural. A plain entry carries one.
            if len(forms) > 1 or (len(forms) == 1 and "%n" in source):
                if len(forms) < want:
                    errors.append(
                        f"{label}: plural {show(source)} has {len(forms)}, want {want}"
                    )
            for form in forms:
                if blank(form):
                    errors.append(f"{label}: empty {show(source)}")
                    break
        for context, source in sorted(shown - kde_translated(path)):
            if source in messages:
                errors.append(f"{label}: {show(source)} is not in the context {context}")


def check_windows(errors: list[str]) -> None:
    base = ROOT / "gui/windows/Strings"
    src = resw_strings(base / "en-US" / "Resources.resw")
    prefixes = {key.split("_")[0] for key in src if "_" in key}
    for path in sorted((ROOT / "gui/windows").glob("*.cs")):
        for key in re.findall(r'"([A-Z][A-Za-z0-9]*_[A-Za-z0-9_]*[A-Za-z0-9])"', path.read_text(encoding="utf-8")):
            if key not in src and key.split("_")[0] in prefixes:
                errors.append(f"windows {path.name}: {key} is in no catalog")
    for _lang, folder in WIN_DIRS.items():
        path = base / folder / "Resources.resw"
        label = f"windows {folder}"
        if not path.is_file():
            errors.append(f"{label}: catalog missing")
            continue
        got = resw_strings(path)
        for key in src:
            if key not in got:
                errors.append(f"{label}: missing {key}")
            elif blank(got[key]):
                errors.append(f"{label}: empty {key}")


def self_check() -> None:
    src = r"""
    // _("hidden")
    /* ngettext("no", "nope", 1) */
    _("Hello");
    ngettext("%u track", "%u tracks", n);
    _("say \"hi\"");
    _("line "
      "two");
    char *s = _("only once");
    """
    got = c_messages(src)
    expect = [
        ("Hello", None),
        ("%u track", "%u tracks"),
        ('say "hi"', None),
        ("line two", None),
        ("only once", None),
    ]
    if got != expect:
        raise SystemExit(f"extractor self-check failed: {got!r}")
    cpp = r"""
    tr("One");
    tr("Sign in "
       "please.");
    QCoreApplication::translate("LoginHelper", "Log in to Deezer");
    tr("%n track(s)", "", n);
    """
    got_cpp = cpp_messages(cpp)
    expect_cpp = ["One", "Sign in please.", "Log in to Deezer", "%n track(s)"]
    if got_cpp != expect_cpp:
        raise SystemExit(f"Qt extractor self-check failed: {got_cpp!r}")
    contexts = cpp_contexts('QString A::b(int c) {\n  tr("One"); C::tr("Two");\n}\nclass D {\n  tr("Three");\n};\n')
    if contexts != {("A", "One"), ("C", "Two"), ("D", "Three")}:
        raise SystemExit(f"Qt context self-check failed: {contexts!r}")
    po = (
        'msgid ""\n'
        'msgstr ""\n'
        '"Plural-Forms: nplurals=2; plural=(n > 1);\\n"\n'
        "\n"
        'msgid "Hello"\n'
        'msgstr "Bonjour"\n'
        "\n"
        "#, fuzzy\n"
        'msgid "Old"\n'
        'msgstr "Ancien"\n'
    )
    entries = parse_po(po)
    by_id = {e.msgid: e for e in entries}
    if by_id["Hello"].msgstr[0] != "Bonjour" or by_id["Hello"].fuzzy:
        raise SystemExit("po self-check failed on Hello")
    if not by_id["Old"].fuzzy or by_id["Old"].msgstr[0] != "Ancien":
        raise SystemExit("po self-check failed on fuzzy")
    if po_header_nplurals(po) != 2:
        raise SystemExit("po header self-check failed")
    strings = parse_strings(
        '/* c */\n"Home" = "Home";\n"Say \\"hi\\"" = "Say \\"hi\\"";\n'
    )
    if strings.get("Home") != "Home" or strings.get('Say "hi"') != 'Say "hi"':
        raise SystemExit(f"strings self-check failed: {strings!r}")
    if plural_translation_gap(True, None, ("other",), "%d 次") is not None:
        raise SystemExit("one-form plural stored as a string should pass")
    if plural_translation_gap(True, None, ("other",), "  ") != "empty":
        raise SystemExit("blank one-form plural should fail")
    if plural_translation_gap(True, None, ("one", "other"), "1 minute") != "missing":
        raise SystemExit("flat plural on a multi-form locale should fail")
    if plural_translation_gap(False, None, ("one", "other"), "minutes") is not None:
        raise SystemExit("a plain source string should not require plural forms")


def main() -> int:
    self_check()
    errors: list[str] = []
    check_android(errors)
    check_ios(errors)
    check_macos(errors)
    check_gnome(errors)
    check_kde(errors)
    check_windows(errors)
    if errors:
        print(f"{len(errors)} catalog error(s):", file=sys.stderr)
        for err in errors:
            print(err, file=sys.stderr)
        return 1
    print(
        "catalogs ok: android, ios, macos, gnome, kde, windows "
        "(fr es ar hi ru zh)"
    )
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except ParseError as exc:
        print(f"catalog parse error: {exc}", file=sys.stderr)
        sys.exit(1)
