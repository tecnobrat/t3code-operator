import io
import json
import unittest
from unittest.mock import patch

import codex_review

HEAD = "a" * 40
OLD = HEAD[:-1] + "b"


def summary(sha, status="completed", author=codex_review.BOT):
    state = {"code_review": {"commit_sha": sha, "status": status, "has_any_findings": True}}
    return {
        "user": {"login": author},
        "body": f"<!-- codex-review-state:v1 {json.dumps(state)} -->",
    }


@patch.dict(
    "os.environ",
    GITHUB_API_URL="https://api.github.com",
    GITHUB_REPOSITORY="example/repo",
    GH_TOKEN="test",
    PR_NUMBER="1",
    HEAD_SHA=HEAD,
)
class CodexReviewTest(unittest.TestCase):
    def check(self, *pages):
        responses = [io.BytesIO(json.dumps(page).encode()) for page in pages]
        with patch("codex_review.urlopen", side_effect=responses):
            return codex_review.reviewed(1, HEAD)

    def test_completed_review_with_findings_on_second_page(self):
        self.assertTrue(self.check([{"user": None}] * 100, [summary(HEAD)]))

    def test_only_completed_bot_review_for_full_head_sha_counts(self):
        comments = [summary(HEAD, author="contributor"), summary(OLD), summary(HEAD, "in_progress")]
        self.assertFalse(self.check(comments, []))

    def test_submitted_review_without_summary(self):
        review = {"user": {"login": codex_review.BOT}, "commit_id": HEAD, "submitted_at": "2026-01-01T00:00:00Z"}
        self.assertTrue(self.check([], [review]))
        self.assertFalse(self.check([], [dict(review, commit_id=OLD), dict(review, submitted_at=None)]))

    @patch("builtins.print")
    @patch("codex_review.time.sleep")
    @patch("codex_review.reviewed", side_effect=[TimeoutError(), False, True])
    def test_retries_transient_failure_and_pending_review(self, reviewed, sleep, output):
        codex_review.main()
        self.assertEqual(sleep.call_count, 2)
        reviewed.assert_called_with("1", HEAD)

    @patch("codex_review.time.monotonic", side_effect=[0, 0, 1, 15 * 60])
    @patch("codex_review.time.sleep")
    @patch("codex_review.reviewed", return_value=False)
    def test_missing_review_fails_after_deadline(self, reviewed, sleep, clock):
        with self.assertRaisesRegex(SystemExit, "No completed Codex review"):
            codex_review.main()
