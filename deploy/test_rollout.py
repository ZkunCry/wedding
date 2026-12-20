import io
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch, call

import rollout as deploy


class DeploymentTests(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)

    def test_only_successful_main_from_original_repo(self):
        repo = {"id": deploy.REPO_ID}
        run = dict(repository=repo, head_repository=repo, event="push", head_branch="main",
                   status="completed", conclusion="success", id=3, run_attempt=2,
                   head_sha="a"*40, path=".github/workflows/ci.yml")
        self.assertEqual(deploy.select_run([run]), ("a"*40, "wedding-3-2"))
        for change in (dict(event="pull_request"), dict(head_branch="dev"),
                       dict(head_repository={"id": 123}), dict(status="in_progress"),
                       dict(conclusion="failure"), dict(path="other.yml")):
            self.assertIsNone(deploy.select_run([run | change]))
        self.assertIsNone(deploy.select_run([run | dict(conclusion="failure"), run]))

    def archive(self, extra=None):
        path = self.root / "build.tar.gz"
        with tarfile.open(path, "w:gz") as out:
            for name in ("wedding", "dist/index.html", "dist/assets/index-DKz.js"):
                out.addfile(tarfile.TarInfo(name))
            if extra:
                out.addfile(extra)
        return path

    def test_image_contains_only_new_files(self):
        image = self.root / "image.tar"
        deploy.rootfs(self.archive(), image)
        with tarfile.open(image) as result:
            self.assertEqual(result.getnames(), ["app/wedding", "app/dist/index.html", "app/dist/assets/index-DKz.js"])
            self.assertEqual(result.getmember("app/wedding").mode, 0o555)
        link = tarfile.TarInfo("dist/link")
        link.type = tarfile.SYMTYPE
        for extra in [link, tarfile.TarInfo("dist/../.data/file"), tarfile.TarInfo(".env"), tarfile.TarInfo("wedding")]:
            with self.assertRaises(ValueError):
                deploy.rootfs(self.archive(extra), image)

    def test_wrong_digest_aborts(self):
        release = dict(target_commitish="sha", tag_name="test", draft=False,
                       assets=[dict(name=deploy.ARCHIVE, size=1, digest="sha256:invalid")])
        with patch.object(deploy, "metadata", return_value=release), patch.object(deploy, "urlopen", return_value=io.BytesIO(b"x")):
            with self.assertRaises(ValueError):
                deploy.fetch("test", "sha", self.root / "download")
        self.assertFalse((self.root / "download").exists())

    def test_failed_activation_restores_image(self):
        with patch.object(deploy, "STATE", self.root), patch.object(deploy, "snapshot") as backup, \
                patch.object(deploy, "run") as docker, patch.object(deploy, "activate", side_effect=[RuntimeError(), None]) as activate:
            with self.assertRaises(RuntimeError):
                deploy.rollout("test")
            backup.assert_called_once()
            docker.assert_called_once_with("docker", "tag", deploy.CURRENT, deploy.PREVIOUS)
            self.assertEqual(activate.call_args_list, [call(deploy.CANDIDATE), call(deploy.PREVIOUS)])
        self.assertEqual((self.root / "failed").read_text(), "test")
        self.assertFalse((self.root / "active").exists())
