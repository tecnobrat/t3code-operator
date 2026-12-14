import json
import os
import re
import time
from http.client import HTTPException
from urllib.request import Request, urlopen

BOT = "chatgpt-codex-connector[bot]"


def codex_entries(path):
    base = f"{os.environ['GITHUB_API_URL']}/repos/{os.environ['GITHUB_REPOSITORY']}"
    headers = {"Authorization": f"Bearer {os.environ['GH_TOKEN']}"}
    page = 1
    while True:
        request = Request(f"{base}/{path}?per_page=100&page={page}", headers=headers)
        with urlopen(request, timeout=10) as response:
            entries = json.load(response)
        for entry in entries:
            if (entry.get("user") or {}).get("login") == BOT:
                yield entry
        if len(entries) < 100:
            return
        page += 1


def reviewed(pr, sha):
    # The summary is edited in place. Its embedded state names the full commit,
    # unlike the displayed table (short SHA) and PR reactions (no SHA).
    for comment in codex_entries(f"issues/{pr}/comments"):
        match = re.search(r"<!-- codex-review-state:v1 (.*?) -->", comment["body"])
        if not match:
            continue
        try:
            state = json.loads(match[1])
        except json.JSONDecodeError:
            continue
        review = state.get("code_review") if isinstance(state, dict) else None
        if isinstance(review, dict) and review.get("commit_sha") == sha and review.get("status") == "completed":
            return True

    return any(
        review.get("commit_id") == sha and review.get("submitted_at")
        for review in codex_entries(f"pulls/{pr}/reviews")
    )


def main():
    pr, sha = os.environ["PR_NUMBER"], os.environ["HEAD_SHA"]
    deadline = time.monotonic() + 14 * 60
    print(f"Waiting for Codex to review {sha} on PR #{pr}.")
    while time.monotonic() < deadline:
        try:
            if reviewed(pr, sha):
                print(f"Codex finished reviewing {sha}. Check the PR for findings.")
                return
        except (OSError, HTTPException, json.JSONDecodeError) as error:
            print(f"::warning::Could not read Codex review activity, retrying: {error}")
        time.sleep(min(20, max(0, deadline - time.monotonic())))
    raise SystemExit(f"No completed Codex review for {sha}. Request @codex review and rerun this check.")


if __name__ == "__main__":
    main()
