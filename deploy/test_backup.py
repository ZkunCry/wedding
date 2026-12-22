from contextlib import closing
from pathlib import Path
import sqlite3
import tempfile
import unittest

from backup import save


class BackupTests(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.source = self.root / "live.db"
        self.copies = self.root / "copies"
        self.copies.mkdir()
        for day in range(1, 31):
            (self.copies / f"wedding-202501{day:02d}T010000000000Z.db").touch()
        (self.copies / "before-deploy.db").touch()

    def test_restore_wal_and_rotate(self):
        with closing(sqlite3.connect(self.source)) as live:
            live.execute("PRAGMA journal_mode=WAL")
            live.execute("CREATE TABLE replies(id INTEGER)")
            live.execute("INSERT INTO replies VALUES (1)")
            live.commit()
            live.execute("INSERT INTO replies VALUES (2)")
            path = save(self.source, self.copies)
        with closing(sqlite3.connect(path)) as saved, closing(sqlite3.connect(":memory:")) as restored:
            saved.backup(restored)
            self.assertEqual(restored.execute("SELECT id FROM replies").fetchall(), [(1,)])
        self.assertEqual(len(list(self.copies.glob("wedding-*.db"))), 30)
        self.assertFalse((self.copies / "wedding-20250101T010000000000Z.db").exists())
        self.assertTrue((self.copies / "before-deploy.db").exists())

    def test_failed_snapshot_keeps_all_copies(self):
        before = set(self.copies.iterdir())
        self.source.write_bytes(b"invalid SQLite database")
        with self.assertRaises(sqlite3.DatabaseError):
            save(self.source, self.copies)
        self.assertEqual(set(self.copies.iterdir()), before)
