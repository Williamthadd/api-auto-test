"""Calls the user's transform() and checks what it returns.

This file is fixed code. The user's script and the rows arrive as data. It runs in
Pyodide, inside a sealed worker that has no network and no access to the app.
"""

import collections.abc
import datetime
import inspect
import io
import json
import linecache
import math
import sys
import traceback
import types

SCRIPT = "script.py"

HINTS = {
    "ModuleNotFoundError": (
        "Only Python's standard library is available here. Your rows are already in `rows`, "
        "so openpyxl and pandas are not needed."
    ),
    "FileNotFoundError": "The script cannot open files. Your rows are already in `rows`.",
    "ZoneInfoNotFoundError": (
        "Time zone names are not available here. Use a fixed offset, for example "
        "timezone(timedelta(hours=7))."
    ),
}

# How to turn common values into something JSON can hold.
CONVERT = {
    "datetime": "Use .isoformat() or .strftime(...).",
    "date": "Use .isoformat() or .strftime(...).",
    "time": "Use .isoformat() or .strftime(...).",
    "timedelta": "Use str(...) or .total_seconds().",
    "Decimal": "Use str(...) or float(...).",
    "set": "Use sorted(...) or list(...).",
    "frozenset": "Use sorted(...) or list(...).",
    "bytes": "Use .decode().",
    "UUID": "Use str(...).",
}


class ResultError(Exception):
    """transform() returned something that cannot be sent. The text is for the user."""


class Output(io.TextIOBase):
    """Keeps what the script prints, up to a limit."""

    def __init__(self, limit):
        self._parts = []
        self._left = limit

    def writable(self):
        return True

    def write(self, text):
        if self._left > 0:
            self._parts.append(text[: self._left])
            self._left -= len(text)
            if self._left <= 0:
                self._parts.append("\n… more output was left out")
        return len(text)

    def text(self):
        return "".join(self._parts)


class Context:
    """The second argument of transform()."""

    def __init__(self, file_name, sheet):
        self.file_name = file_name
        self.sheet = sheet
        self._skipped = []

    def skip(self, label, reason=""):
        """Reports a row or group that is left out on purpose."""
        self._skipped.append({"label": str(label), "reason": str(reason)})


def _cell(value):
    if type(value) is not dict:
        return value
    kind = value["kind"]
    if kind == "datetime":
        return datetime.datetime.fromisoformat(value["iso"])
    if kind == "time":
        return datetime.time.fromisoformat(value["iso"])
    if kind == "duration":
        return datetime.timedelta(seconds=value["seconds"])
    return int(value["digits"])


def _rows(columns, rows):
    return [
        {"_row": r["row"], **dict(zip(columns, map(_cell, r["cells"])))} for r in rows
    ]


def _problem(value, path):
    """Says where `value` holds something that JSON cannot, or returns None."""
    if value is None or isinstance(value, (str, int)):
        return None
    if isinstance(value, float):
        if math.isfinite(value):
            return None
        return f"{path} is {value}, which JSON cannot hold."
    if isinstance(value, dict):
        for key, item in value.items():
            if not (key is None or isinstance(key, (str, int, float))):
                return f"{path} has the key {key!r}. A key must be text."
            found = _problem(item, f"{path}.{key}")
            if found:
                return found
        return None
    if isinstance(value, (list, tuple)):
        for i, item in enumerate(value):
            found = _problem(item, f"{path}[{i}]")
            if found:
                return found
        return None
    name = type(value).__name__
    return f"{path} is a {name}, which JSON cannot hold. {CONVERT.get(name, '')}".rstrip()


def _dumps(body, where):
    if body is None:
        raise ResultError(f"{where} has the body None.")
    if isinstance(body, str):
        # The script already made JSON, probably with json.dumps(). Encoding it again
        # would send one long text instead of the data.
        try:
            if isinstance(json.loads(body), (dict, list)):
                return body
        except ValueError:
            pass
        raise ResultError(f"{where}: the body is text that is not JSON. Return a dict or a list.")
    try:
        return json.dumps(body, ensure_ascii=False, allow_nan=False, separators=(",", ":"))
    except RecursionError:
        raise ResultError(f"{where}: the body is nested too deeply.") from None
    except (TypeError, ValueError) as e:
        if "Circular" in str(e):
            raise ResultError(f"{where}: the body contains itself.") from None
        raise ResultError(f"{where}: {_problem(body, 'body') or e}") from None


SHAPE = '{"label": "...", "body": ...}'


def _items(value, limit):
    if value is None:
        raise ResultError(f"transform() returned nothing. It must return a list of {SHAPE}.")
    if isinstance(value, collections.abc.Mapping) and "body" in value:
        value = [value]
    if isinstance(value, (str, bytes, collections.abc.Mapping)) or not isinstance(
        value, collections.abc.Iterable
    ):
        raise ResultError(
            f"transform() returned a {type(value).__name__}. It must return a list of {SHAPE}."
        )
    out = []
    for n, item in enumerate(value, 1):
        if n > limit:
            raise ResultError(
                f"transform() made more than {limit:,} requests, which is the limit. "
                "Split the file, or put more rows in each body."
            )
        if not isinstance(item, collections.abc.Mapping) or "body" not in item:
            raise ResultError(f'Item {n} has no "body". Each item must look like {SHAPE}.')
        label = item.get("label")
        label = f"Request {n}" if label is None or str(label).strip() == "" else str(label)
        out.append({"label": label, "body": _dumps(item["body"], f"Item {n} ({label})")})
    return out


def _call(function, rows, ctx):
    try:
        inspect.signature(function).bind(rows, ctx)
    except TypeError:
        return function(rows)  # def transform(rows): a script that skips nothing
    except ValueError:
        pass  # no signature to look at
    return function(rows, ctx)


def _error(e, columns):
    if isinstance(e, ResultError):
        return {"message": str(e)}
    name = type(e).__name__
    if isinstance(e, SyntaxError) and e.filename == SCRIPT:
        return {
            "message": f"{name}: {e.msg}",
            "line": e.lineno or 1,
            "column": e.offset or 1,
            "details": "".join(traceback.format_exception_only(type(e), e)),
        }
    # Show the user's own code first, without the frames of this file.
    tb = e.__traceback__
    while tb is not None and tb.tb_frame.f_code.co_filename != SCRIPT:
        tb = tb.tb_next
    line = None
    step = tb
    while step is not None:
        if step.tb_frame.f_code.co_filename == SCRIPT:
            line = step.tb_lineno
        step = step.tb_next
    text = str(e)
    out = {
        "message": f"{name}: {text}" if text else name,
        "details": "".join(traceback.format_exception(type(e), e, tb)),
    }
    if line is not None:
        out["line"] = line
    if name in HINTS:  # before KeyError: ZoneInfoNotFoundError is one too
        out["hint"] = HINTS[name]
    elif isinstance(e, KeyError) and e.args and isinstance(e.args[0], str) and e.args[0] not in columns:
        out["hint"] = f"If this should be a column: the columns are {', '.join(columns)}."
    elif isinstance(e, SystemExit):
        out["message"] = "The script stopped itself with exit()."
    return out


async def run(payload, source):
    """Returns the result as JSON text (see runner.js for its shape)."""
    job = json.loads(payload)
    output = Output(job["maxOutput"])
    ctx = Context(job["fileName"], job["sheet"])
    result = {"items": []}
    # A module of its own, so that the script cannot be confused with this file.
    # Its name is not "__main__": a test block at the end of a script must not run.
    module = types.ModuleType("script")
    module.__file__ = SCRIPT
    sys.modules["script"] = module
    linecache.cache[SCRIPT] = (len(source), None, source.splitlines(True), SCRIPT)
    streams = sys.stdout, sys.stderr
    sys.stdout = sys.stderr = output
    try:
        exec(compile(source, SCRIPT, "exec", dont_inherit=True), module.__dict__)
        transform = getattr(module, "transform", None)
        if not callable(transform):
            raise ResultError("The script needs a function called transform(rows, ctx).")
        value = _call(transform, _rows(job["columns"], job["rows"]), ctx)
        if inspect.isawaitable(value):
            value = await value
        result["items"] = _items(value, job["maxItems"])
    except BaseException as e:  # also SystemExit, which is not an Exception
        result["error"] = _error(e, job["columns"])
    finally:
        sys.stdout, sys.stderr = streams
    result["skipped"] = ctx._skipped
    result["output"] = output.text()
    return json.dumps(result)
