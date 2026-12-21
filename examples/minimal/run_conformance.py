"""Run the core conformance suite against the minimal example provider.

Usage: pip install ../../conformance && python run_conformance.py

Two runs. The core suite reads and refuses only, and is the one safe against a real
application. The replay suite then performs a mutation, twice, to prove a repeated command
runs once; it is run here only because the example's world is disposable.

Exit code 0 when the core run EARNS assurance level A (verified semantic control): nothing failed, and no core vector went
ungraded, and every replay vector passed. A skip is not a pass — a provider that offers nothing addressable can be probed by
nothing at all, and verdicting on "did anything fail" handed such a run a clean exit.
Skips of the optional-feature vectors (preview, cancellation, an undo never claimed) are
honest absences and do not disqualify.
"""

import asyncio
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from provider import FakeProvider, FakeReplayFixture  # noqa: E402

from uap_core.conformance import ConformanceReport, run_core_conformance  # noqa: E402
from uap_core.replay_conformance import run_replay_conformance  # noqa: E402


def show(report: ConformanceReport) -> bool:
    for result in report.results:
        state = "SKIP" if result.skipped else ("PASS" if result.passed else "FAIL")
        line = f"{state:4} {result.id}"
        if result.detail:
            line += f" — {result.detail}"
        print(line)
    for result in report.unproven:
        print(f"UNPROVEN {result.id} — {result.detail}")
    return report.earns_control_ready


def main() -> int:
    earned = show(asyncio.run(run_core_conformance(FakeProvider())))
    replayed = show(asyncio.run(run_replay_conformance(FakeReplayFixture)))
    print(f"{'PASS' if earned and replayed else 'FAIL'}: com.example.fake")
    return 0 if earned and replayed else 1


if __name__ == "__main__":
    raise SystemExit(main())
