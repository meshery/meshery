"""Tests for the pull request triage script."""

import contextlib
import io
import json
import os
import re
import unittest
from datetime import datetime, timedelta, timezone
from unittest import mock

import pr_triage as triage

NOW = datetime(2026, 1, 31, tzinfo=timezone.utc)
CONFIG = triage.load_config({"EXEMPT_LABELS": "pr/hold, pr/do-not-merge"})
AUTHOR = {"login": "author", "__typename": "User"}
PERSON = {"login": "maintainer", "__typename": "User"}
BOT = {"login": "github-actions", "__typename": "Bot"}


def ago(days):
    return (NOW - timedelta(days=days)).strftime("%Y-%m-%dT%H:%M:%SZ")


def history(*items, older=False):
    nodes = [{"createdAt": ago(days), "author": actor} for actor, days in items]
    return {"pageInfo": {"hasPreviousPage": older, "startCursor": "older"}, "nodes": nodes}


def make_pr(opened, number=1, commit=None, labels=(), comments=(), reviews=(), pushes=(), restarts=(), **fields):
    return {
        "number": number,
        "state": "OPEN",
        "isDraft": False,
        "createdAt": ago(opened),
        "author": AUTHOR,
        "assignees": {"totalCount": 0},
        "reviewRequests": {"totalCount": 0},
        "labels": {"nodes": [{"name": name} for name in labels]},
        "commits": {"nodes": [{"commit": {"committedDate": ago(opened if commit is None else commit)}}]},
        "comments": history(*comments),
        "reviews": history(*reviews),
        "pushes": history(*pushes),
        "restarts": history(*restarts),
        **fields,
    }


class WantedLabelsTest(unittest.TestCase):
    def check(self, expected, pr):
        self.assertEqual(triage.wanted_labels(pr, NOW, CONFIG), expected)

    def test_needs_triage_starts_at_the_threshold(self):
        self.check(set(), make_pr(6))
        self.check({triage.NEEDS_TRIAGE}, make_pr(7))

    def test_stale_starts_at_the_threshold(self):
        self.check(set(), make_pr(29, assignees={"totalCount": 1}))
        self.check({triage.STALE}, make_pr(30, assignees={"totalCount": 1}))

    def test_a_reviewer_or_assignee_means_no_triage(self):
        self.check(set(), make_pr(10, assignees={"totalCount": 1}))
        self.check(set(), make_pr(10, reviewRequests={"totalCount": 1}))
        self.check(set(), make_pr(10, reviews=[(PERSON, 9)]))

    def test_reviews_by_bots_and_the_author_are_not_a_reviewer(self):
        self.check({triage.NEEDS_TRIAGE}, make_pr(10, reviews=[(BOT, 9), (AUTHOR, 8)]))

    def test_activity_by_a_person_resets_stale(self):
        self.check({triage.NEEDS_TRIAGE, triage.STALE}, make_pr(90))
        self.check({triage.NEEDS_TRIAGE}, make_pr(90, commit=2))
        self.check({triage.NEEDS_TRIAGE}, make_pr(90, comments=[(AUTHOR, 2)]))
        self.check({triage.NEEDS_TRIAGE}, make_pr(90, comments=[(None, 2)]))  # deleted account
        self.check({triage.NEEDS_TRIAGE}, make_pr(90, pushes=[(AUTHOR, 2)]))

    def test_activity_by_a_bot_does_not_reset_stale(self):
        self.check({triage.NEEDS_TRIAGE, triage.STALE}, make_pr(90, comments=[(PERSON, 60), (BOT, 1)]))
        self.check({triage.NEEDS_TRIAGE, triage.STALE}, make_pr(90, pushes=[(BOT, 1)]))
        self.check({triage.STALE}, make_pr(90, restarts=[(BOT, 2)]))

    def test_a_review_counts_from_when_it_was_submitted(self):
        def reviewed(submitted):
            pr = make_pr(90, reviews=[(PERSON, 80)])
            pr["reviews"]["nodes"][0]["submittedAt"] = submitted
            return pr

        self.check(set(), reviewed(ago(2)))
        self.check({triage.STALE}, reviewed(ago(60)))
        self.check({triage.NEEDS_TRIAGE, triage.STALE}, reviewed(None))  # not submitted yet

    def test_reopened_or_ready_restarts_the_wait(self):
        self.check(set(), make_pr(90, restarts=[(AUTHOR, 2)], pushes=[(AUTHOR, 1)] * triage.RECENT))

    def test_left_alone(self):
        self.check(None, make_pr(90, state="CLOSED"))
        self.check(None, make_pr(90, isDraft=True))
        self.check(None, make_pr(90, author=BOT))
        self.check(None, make_pr(90, labels=["pr/hold"]))


class ReadBackTest(unittest.TestCase):
    def labels(self, name, recent, *older):
        """Labels for a pull request whose history continues on older pages."""
        pages = [{"pullRequest": {name: history(*page, older=page is not older[-1])}} for page in older]
        pr = {**make_pr(90), name: history(*recent, older=True)}
        with mock.patch.object(triage, "graphql", side_effect=pages) as graphql:
            wanted = triage.wanted_labels(triage.read_back("o/r", pr), NOW, CONFIG)
        return wanted, graphql.call_count

    def test_bots_cannot_bury_or_stand_in_for_a_comment(self):
        both, bots = {triage.NEEDS_TRIAGE, triage.STALE}, [(BOT, 1)] * triage.RECENT
        self.assertEqual(self.labels("comments", bots, [(BOT, 2)], [(PERSON, 3)]), ({triage.NEEDS_TRIAGE}, 2))
        self.assertEqual(self.labels("comments", bots, [(PERSON, 60)]), (both, 1))
        self.assertEqual(self.labels("comments", bots, [(BOT, 80)]), (both, 1))

    def test_a_full_page_of_reviews_is_not_a_reviewer(self):
        own = [(BOT, 1), (AUTHOR, 1)] * triage.RECENT
        self.assertEqual(self.labels("reviews", own, [(AUTHOR, 80)]), ({triage.NEEDS_TRIAGE}, 1))
        self.assertEqual(self.labels("reviews", own, [(PERSON, 80)]), (set(), 1))

    def test_stops_at_the_first_person(self):
        self.assertEqual(self.labels("comments", [(PERSON, 2)], [(PERSON, 80)])[1], 0)


class PlanTest(unittest.TestCase):
    def test_only_changes_what_differs(self):
        prs = [
            make_pr(10, number=1, labels=[triage.NEEDS_TRIAGE]),
            make_pr(10, number=2, labels=[triage.NEEDS_TRIAGE, "area/ci"], reviews=[(PERSON, 1)]),
            make_pr(1, number=3),
        ]
        changes, totals = triage.make_plan(prs, NOW, CONFIG)
        self.assertEqual(changes, [{"number": 2, "add": [], "remove": [triage.NEEDS_TRIAGE]}])
        self.assertEqual((totals["open"], totals[triage.NEEDS_TRIAGE], totals["to_label"]), (3, 1, 0))

    def test_cap_takes_the_longest_waiting_first_and_still_removes(self):
        prs = [make_pr(days, number=days) for days in (8, 20, 9)]
        prs.append(make_pr(7, number=7, labels=[triage.STALE], assignees={"totalCount": 1}))
        changes, totals = triage.make_plan(prs, NOW, {**CONFIG, "max_prs": 2})
        self.assertEqual([c["number"] for c in changes if c["add"]], [20, 9])
        self.assertEqual([c["number"] for c in changes if c["remove"]], [7])
        self.assertEqual(totals["to_label"], 3)


class MainTest(unittest.TestCase):
    def run_main(self, mode, prs, earlier="", fail_on=None, later=None):
        """Run main() against a fake `gh` and return (exit code, output, write calls).

        `later` is what the pull requests look like after the scan, if they changed.
        """
        writes = []

        def fake_gh(*args, **_):
            one = re.search(r"pullRequest\(number: (\d+)\)", args[2])
            if one:
                pr = next(pr for pr in later or prs if pr["number"] == int(one[1]))
                return json.dumps({"data": {"repository": {"pullRequest": pr}}})
            if args[0] == "graphql":
                # Two pages, to prove the cursor is followed.
                second = "cursor=next" in args
                page = {"hasNextPage": not second, "endCursor": "next"}
                nodes = prs[1:] if second else prs[:1]
                return json.dumps({"data": {"repository": {"pullRequests": {"pageInfo": page, "nodes": nodes}}}})
            if args[0] != "-X":
                return earlier
            if fail_on and fail_on in args[2]:
                raise RuntimeError("locked")
            writes.append(args[1:])
            return ""

        env = {"GITHUB_REPOSITORY": "o/r", "MODE": mode, "EXEMPT_LABELS": "pr/hold", "GITHUB_STEP_SUMMARY": ""}
        out = io.StringIO()
        with mock.patch.object(triage, "gh", fake_gh), mock.patch.object(triage.time, "sleep"), \
                mock.patch.dict(os.environ, env), contextlib.redirect_stdout(out):
            return triage.main(), out.getvalue(), writes

    def test_report_is_the_default_and_writes_nothing(self):
        code, out, writes = self.run_main("", [make_pr(90, number=1), make_pr(90, number=2)])
        self.assertEqual((code, writes), (0, []))
        self.assertIn("[#1](https://github.com/o/r/pull/1) | pr/needs-triage, pr/stale", out)
        self.assertIn("[#2]", out)

    def test_label_mode_does_not_comment(self):
        prs = [make_pr(90, number=1), make_pr(9000, number=2, labels=[triage.STALE], commit=-9000)]
        _, _, writes = self.run_main("label", prs)
        self.assertEqual([" ".join(w[:2]) for w in writes], [
            "DELETE repos/o/r/issues/2/labels/pr%2Fstale",
            "POST repos/o/r/issues/2/labels",
            "POST repos/o/r/issues/1/labels",
        ])

    def test_comment_mode_reminds_once(self):
        _, _, writes = self.run_main("comment", [make_pr(90)])
        self.assertEqual([w[1] for w in writes], ["repos/o/r/issues/1/comments", "repos/o/r/issues/1/labels"])
        self.assertIn(triage.MARKER, writes[0][3])
        _, _, writes = self.run_main("comment", [make_pr(90)], earlier=triage.MARKER)
        self.assertEqual([w[1] for w in writes], ["repos/o/r/issues/1/labels"])

    def test_a_failed_reminder_leaves_the_label_off_for_the_next_run(self):
        code, _, writes = self.run_main("comment", [make_pr(90)], fail_on="/comments")
        self.assertEqual((code, writes), (1, []))

    def test_changes_made_after_the_scan_are_respected(self):
        for change in ({"labels": ["pr/hold"]}, {"isDraft": True}, {"state": "CLOSED"}):
            with self.subTest(change):
                code, _, writes = self.run_main("comment", [make_pr(90)], later=[make_pr(90, **change)])
                self.assertEqual((code, writes), (0, []))
        _, _, writes = self.run_main("label", [make_pr(90)], later=[make_pr(90, reviewRequests={"totalCount": 1})])
        self.assertEqual([w[1:] for w in writes], [("repos/o/r/issues/1/labels", "-f", "labels[]=pr/stale")])

    def test_one_failure_does_not_stop_the_rest(self):
        code, out, writes = self.run_main("label", [make_pr(90, number=1), make_pr(80, number=2)], fail_on="/1/")
        self.assertEqual((code, [w[1] for w in writes]), (1, ["repos/o/r/issues/2/labels"]))
        self.assertIn("::warning::Could not update #1: locked", out)

    def test_unknown_mode_is_refused(self):
        with self.assertRaises(SystemExit):
            self.run_main("close", [])


if __name__ == "__main__":
    unittest.main()
