#!/usr/bin/env python3
"""The checked-in Role Pipeline example and the live updater must not drift."""
import importlib.util
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts" / "update-live-role-pipeline.py"
EXAMPLE = ROOT / "docs" / "examples" / "role-pipeline.workflow.yml"


def load_updater():
    spec = importlib.util.spec_from_file_location("update_live_role_pipeline", SCRIPT)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class RolePipelineParityTest(unittest.TestCase):
    def setUp(self) -> None:
        self.updater = load_updater()
        example = yaml.safe_load(EXAMPLE.read_text())
        self.steps = {step["name"]: step for step in example["workflows"][0]["steps"]}

    def test_example_prompts_equal_updater_prompts(self) -> None:
        expected = {
            "Spike": self.updater.SPIKE_PROMPT,
            "Architect": self.updater.ARCHITECT_PROMPT,
            "Implement": self.updater.IMPLEMENT_PROMPT,
            "Review": self.updater.REVIEW_PROMPT,
        }
        for name, prompt in expected.items():
            with self.subTest(step=name):
                self.assertEqual(self.steps[name]["prompt"].strip(), prompt.strip())

    def test_example_steps_match_expected_structure(self) -> None:
        self.assertEqual(list(self.steps), self.updater.EXPECTED_STEPS)

    def test_current_prompt_is_a_known_baseline_and_older_ones_stay_known(self) -> None:
        baselines = self.updater.KNOWN_PRIOR_BASELINES["Architect"]["prompts"]
        self.assertEqual(baselines[0], self.updater.ARCHITECT_PROMPT.strip())
        self.assertEqual(len(set(baselines)), len(baselines))
        self.assertIn(self.updater.ARCHITECT_PROMPT_MINOR_APPROVAL.strip(), baselines)
        self.assertIn(self.updater.ARCHITECT_PROMPT_ENROLL_ONLY.strip(), baselines)
        self.assertIn(self.updater.ARCHITECT_PROMPT_DEPENDENCY_PRIOR.strip(), baselines)

    def test_deployed_implement_and_review_revisions_stay_recognizable(self) -> None:
        implement = self.updater.KNOWN_PRIOR_BASELINES["Implement"]["prompts"]
        review = self.updater.KNOWN_PRIOR_BASELINES["Review"]["prompts"]
        self.assertEqual(implement[0], self.updater.IMPLEMENT_PROMPT.strip())
        self.assertIn(self.updater.IMPLEMENT_PROMPT_ACCEPTANCE_PRIOR.strip(), implement)
        self.assertEqual(len(set(implement)), len(implement))
        self.assertEqual(review[0], self.updater.REVIEW_PROMPT.strip())
        self.assertIn(self.updater.REVIEW_PROMPT_REVIEW_SURFACE_PRIOR.strip(), review)
        self.assertEqual(len(set(review)), len(review))

    def test_design_and_plan_have_distinct_roles(self) -> None:
        prompt = self.updater.ARCHITECT_PROMPT
        self.assertIn("DESIGN AND PLAN ARTIFACTS", prompt)
        self.assertIn("PREFLIGHT BEFORE THE FIRST HANDOFF", prompt)
        self.assertIn("Leave out increment tables, command", prompt)
        self.assertIn("never restate the design's white-box contract prose", prompt)

    def test_review_surface_requires_five_sections_in_order(self) -> None:
        prompt = self.updater.ARCHITECT_PROMPT
        sections = [
            "REVIEWER'S BRIEF",
            "BEHAVIOR DELTA",
            "ACCEPTANCE EXAMPLES",
            "DECISIONS AND ASSUMPTIONS TAKEN ON THE HUMAN'S BEHALF",
            "OUT OF SCOPE",
        ]
        positions = [prompt.index(section) for section in sections]
        self.assertEqual(positions, sorted(positions))
        self.assertIn("one DENIED or FAILED example", prompt)
        self.assertIn("No foo/bar/TODO/placeholder values", prompt)
        self.assertIn("readable\nin five minutes", prompt)

        # The review surface must precede the delivery order, not follow it.
        self.assertLess(prompt.index("REVIEW SURFACE"), prompt.index("DEPENDENCY-AWARE INCREMENTS"))

    def test_review_surface_covers_every_task_type(self) -> None:
        prompt = self.updater.ARCHITECT_PROMPT
        for kind in (
            "API / backend",
            "Data / schema / migration",
            "UI:",
            "CLI / tooling",
            "Library / SDK",
            "Workflow / infra / config",
            "Bugfix:",
            "Refactor:",
        ):
            with self.subTest(kind=kind):
                self.assertIn(kind, prompt)

    def test_high_risk_scale_rule_gates_the_test_stubs(self) -> None:
        prompt = self.updater.ARCHITECT_PROMPT
        self.assertIn("HIGH-RISK", prompt)
        self.assertIn("may collapse to five lines total", prompt)
        self.assertIn("ACCEPTANCE TEST STUBS (HIGH-RISK tasks only)", prompt)
        self.assertIn("Skip this for non-high-risk tasks", prompt)

    def test_examples_bind_implement_and_review(self) -> None:
        self.assertIn(
            "ACCEPTANCE EXAMPLES (the plan's review surface; binding on you)",
            self.updater.IMPLEMENT_PROMPT,
        )
        self.assertIn("fill those stubs instead of", self.updater.IMPLEMENT_PROMPT)
        self.assertIn("ACCEPTANCE EXAMPLE EVIDENCE", self.updater.REVIEW_PROMPT)
        self.assertIn("is a BLOCKER even when the code looks correct", self.updater.REVIEW_PROMPT)

    def test_architect_keeps_example_level_feedback_and_self_check(self) -> None:
        prompt = self.updater.ARCHITECT_PROMPT
        self.assertIn("EXAMPLE-LEVEL REVIEW FEEDBACK", prompt)
        self.assertIn("never renumber", prompt)
        self.assertIn("DESIGN SELF-CHECK", prompt)

    def test_architect_approval_summary_is_the_review(self) -> None:
        prompt = self.updater.ARCHITECT_PROMPT
        self.assertIn("PLAN APPROVAL WALKTHROUGH", prompt)
        self.assertIn("Reviewer's Brief", prompt)
        self.assertIn("two acceptance example IDs the reviewer should check first", prompt)
        self.assertIn("may answer by editing a single", prompt)

    def test_parallelism_decision_stays_binding(self) -> None:
        self.assertIn('"Parallelism: sequential"', self.updater.ARCHITECT_PROMPT)
        self.assertIn(
            'The approved plan\'s "Parallelism:" line is your delegation authorization',
            self.updater.IMPLEMENT_PROMPT,
        )


if __name__ == "__main__":
    unittest.main()
