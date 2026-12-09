# Copyright 2026 Deutsche Telekom AG
#
# SPDX-License-Identifier: Apache-2.0

"""Run: python3 -m unittest discover -s .agents/tools/tests"""

from __future__ import annotations

import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

import field_index_keys  # noqa: E402

SOURCE = """package handler

func list(ctx context.Context) error {
	_ = c.List(ctx, l, client.MatchingFields{"spec.zone": zone})
	_ = c.List(ctx, l, client.MatchingFields{
		// This index is defined elsewhere
		"spec.route": ref,
	})
	_ = c.List(ctx, l, client.MatchingFields{index.ZoneKey: "spec.value", "status.active": "true"})
	_ = c.List(ctx, l, client.MatchingFields{index.ZoneKey: zone})
	_ = r.List(ctx, l, client.MatchingFields{"metadata.name": name})
	_ = mgr.GetFieldIndexer().IndexField(ctx, &v1.Api{}, "status.active", f)
	_ = mgr.GetFieldIndexer().IndexField(
		ctx,
		&v1.Api{Spec: v1.ApiSpec{A: "x", B: "y"}},
		`spec.labelValue`,
		f,
	)
	_ = mgr.GetFieldIndexer().IndexField(ctx, &v1.Api{}, index.ActiveKey, func(o client.Object) []string { return []string{"true"} })
	return nil
}
"""


class FindingsTest(unittest.TestCase):
    def test_reports_only_literal_index_keys(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "handler.go"
            path.write_text(SOURCE, encoding="utf-8")
            found = field_index_keys.findings(str(path))
        self.assertEqual(
            [(entry["line"], entry["detail"]) for entry in found],
            [
                (4, 'MatchingFields key "spec.zone" is a string literal'),
                (7, 'MatchingFields key "spec.route" is a string literal'),
                (9, 'MatchingFields key "status.active" is a string literal'),
                (12, 'IndexField key "status.active" is a string literal'),
                (16, 'IndexField key "spec.labelValue" is a string literal'),
            ],
        )


if __name__ == "__main__":
    unittest.main()
