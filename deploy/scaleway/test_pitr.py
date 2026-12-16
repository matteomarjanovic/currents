import time
import unittest

from pitr.point import check_chain


def wal(n):
    return f"00000001{n // 256:08X}{n % 256:08X}"


class RecoveryPointTests(unittest.TestCase):
    def setUp(self):
        def backup(label, refs):
            return dict(label=label, error=False, database={"id": 1},
                        timestamp={"stop": time.time()}, reference=refs,
                        archive={"start": wal(255)})
        self.info = dict(status={"code": 0}, db=[{"system-id": 45, "id": 1}],
                         backup=[backup("full", None), backup("diff", ["full"])])
        self.files = [wal(i) + "-" + "a" * 40 + ".zst" for i in range(255, 258)]

    def check(self, target=wal(257)):
        def ls(path):
            return [f for f in self.files if path == "archive/currents/18-1/" + f[:16]]
        return check_chain(self.info, "45", target, ls)

    def test_log_boundary(self):
        self.assertEqual(self.check(), "diff")

    def test_wal_gap(self):
        self.files[1] = wal(256) + ".00000028.backup"
        with self.assertRaisesRegex(SystemExit, "Missing archived WAL"):
            self.check()

    def test_stale_backup(self):
        self.info["backup"][-1]["timestamp"]["stop"] = 0
        with self.assertRaisesRegex(SystemExit, "36 hours"):
            self.check()

    def test_broken_full(self):
        self.info["backup"][0]["error"] = True
        with self.assertRaisesRegex(SystemExit, "Invalid backup chain"):
            self.check()

    def test_new_timeline(self):
        with self.assertRaisesRegex(SystemExit, "current timeline"):
            self.check("00000002" + wal(257)[8:])

    def test_wrong_cluster(self):
        self.info["db"][0]["system-id"] = 46
        with self.assertRaisesRegex(SystemExit, "different database"):
            self.check()
