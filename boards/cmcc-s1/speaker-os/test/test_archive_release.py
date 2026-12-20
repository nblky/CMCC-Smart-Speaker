# SPDX-License-Identifier: GPL-2.0-only
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import archive_release


class ArchiveTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.logs = self.root / 'evidence/20261220T034418Z'
        self.logs.mkdir(parents=True)
        (self.root / 'ACCEPTANCE.md').write_text('(evidence/20261220T034418Z/results.json)')

    def test_excludes_build_caches_and_outside_links(self):
        (self.root / 'target').mkdir()
        (self.root / 'target/binary').write_text('temporary')
        (self.root / 'link').symlink_to(self.root / 'ACCEPTANCE.md')
        self.assertEqual(list(archive_release.files(self.root)), [self.root / 'ACCEPTANCE.md'])
        for name in ('link', '../unrelated'):
            with self.assertRaises(ValueError):
                archive_release.copy_file(self.root, self.logs, name)

    def test_does_not_merge_existing_versions_or_accept_unsafe_names(self):
        dest = self.root / 'previous/s1rust.14'
        dest.mkdir(parents=True)
        marker = dest / 'preserve'
        marker.write_text('old')
        for version in ('test-s1rust.14', '../other-s1rust.17', 'test-s1rust.14/unknown'):
            (self.logs / 'results.json').write_text(json.dumps(dict(candidate=dict(version=version))))
            with self.assertRaises(ValueError):
                archive_release.archive(self.root)
            self.assertEqual(marker.read_text(), 'old')

    def test_changed_source_rejected_before_manifest_is_written(self):
        with patch.object(archive_release, 'source_hashes', return_value='replacement'):
            with self.assertRaisesRegex(ValueError, 'changed during'):
                archive_release.manifests(self.root, self.logs, 'previous')
        self.assertFalse((self.logs / 'tools.sha256').exists())


if __name__ == '__main__':
    unittest.main()
