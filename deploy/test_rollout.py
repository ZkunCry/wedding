from contextlib import closing
import io
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import patch, call

import rollout as deploy


class DeploymentTests(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)

    def test_snapshot_replaces_previous_copy_and_restores(self):
        source = self.root / "wedding.db"
        snapshot = self.root / "before-deploy.db"
        with patch.object(deploy, "STATE", self.root), patch.object(deploy, "DATABASE", source), \
                closing(sqlite3.connect(source)) as live:
            live.execute("CREATE TABLE replies(id INTEGER PRIMARY KEY)")
            for count in (1, 2):
                live.execute("INSERT INTO replies DEFAULT VALUES")
                live.commit()
                deploy.snapshot()
                self.assertFalse((self.root / "pending.db").exists())
                with closing(sqlite3.connect(snapshot)) as saved, closing(sqlite3.connect(":memory:")) as restored:
                    saved.backup(restored)
                    self.assertEqual(restored.execute("PRAGMA integrity_check").fetchone(), ("ok",))
                    self.assertEqual(restored.execute("SELECT COUNT(*) FROM replies").fetchone(), (count,))

    def test_restricted_request(self):
        sha = "a"*40
        digest = "sha256:" + "b"*64
        token = "ghs_" + "t"*32
        payload = [sha, digest, "ZkunCry", token]
        self.assertEqual(deploy.read_request(io.StringIO("\n".join(payload)+"\n")), tuple(payload))
        for index, value in [(0, "main"), (1, "latest"), (1, digest+";id"),
                             (2, "--help"), (2, "user\nname"), (3, "")]:
            data = payload.copy()
            data[index] = value
            with self.assertRaises(ValueError):
                deploy.read_request(io.StringIO("\n".join(data)+"\n"))

    def test_wrong_revision_aborts_before_activation(self):
        with patch.object(deploy, "run", side_effect=["", "", '[{"Config":{"Labels":{}}}]']) as run, \
                patch.object(deploy.tempfile, "TemporaryDirectory", return_value=tempfile.TemporaryDirectory(dir=self.root)), \
                patch.object(deploy.subprocess, "run"):
            with self.assertRaises(ValueError):
                deploy.pull("a"*40, "sha256:"+"b"*64, "ZkunCry", "secret")
            self.assertEqual(run.call_count, 3)
            self.assertNotIn("secret", str(run.call_args_list[0].args))
            self.assertEqual(run.call_args_list[0].kwargs["input"], b"secret")

    def test_failed_activation_restores_image(self):
        with patch.object(deploy, "STATE", self.root), patch.object(deploy, "snapshot") as backup, \
                patch.object(deploy, "run") as docker, patch.object(deploy, "activate", side_effect=[RuntimeError(), None]) as activate:
            with self.assertRaises(RuntimeError):
                deploy.rollout("test")
            backup.assert_called_once()
            docker.assert_called_once_with("docker", "tag", deploy.CURRENT, deploy.PREVIOUS)
            self.assertEqual(activate.call_args_list, [call(deploy.CANDIDATE, "test"), call(deploy.PREVIOUS)])
        self.assertEqual((self.root / "failed").read_text(), "test")
        self.assertFalse((self.root / "active").exists())
