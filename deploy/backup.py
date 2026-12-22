from contextlib import closing
from datetime import datetime, timezone
import os
from pathlib import Path
import re
import sqlite3
import tempfile


def save(source, directory):
    with tempfile.TemporaryDirectory(dir=directory) as work:
        pending = Path(work) / "snapshot.db"
        with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True)) as live, \
                closing(sqlite3.connect(pending)) as target:
            live.execute("BEGIN")
            count = live.execute("SELECT COUNT(*) FROM replies").fetchone()[0]
            live.backup(target)
            target.execute("PRAGMA journal_mode=DELETE")

        with closing(sqlite3.connect(pending.as_uri() + "?mode=ro", uri=True)) as saved:
            if saved.execute("PRAGMA integrity_check").fetchall() != [("ok",)]:
                raise RuntimeError("SQLite integrity check failed")
            if saved.execute("SELECT COUNT(*) FROM replies").fetchone() != (count,):
                raise RuntimeError("Reply count mismatch")
        stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
        final = directory / f"wedding-{stamp}.db"
        pending.chmod(0o600)
        pending.replace(final)

    copies = sorted(p for p in directory.iterdir()
                    if re.fullmatch(r"wedding-\d{8}T\d{12}Z\.db", p.name) and p != final)
    for old in copies[:-29]:
        old.unlink()
    print(f"{final} integrity=ok replies={count}")
    return final


if __name__ == "__main__":
    os.umask(0o077)
    save(Path("/var/lib/wedding/wedding.db"), Path("/var/lib/wedding-backups"))
