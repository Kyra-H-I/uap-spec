"""Replay conformance: one effect per ``command_id``, proven against a disposable fixture.

The core suite may not write, so its ``invoke.replay`` vector can only repeat a *refusal*. A
provider with no replay table at all passes that: it refuses the unknown action twice, from
scratch, and the two answers match. The guarantee the protocol actually states — a repeated
``command_id`` never runs the work twice — was graded by nothing.

It cannot be graded safely against a live application, because proving it means performing a
mutation, and the suite does not get to send a real email to find out. So this suite is
**opt-in and fixture-driven**: the implementer hands it a world built to be thrown away, with
a mutation that is safe to perform and a count of effects read from the world itself, not
from the provider's receipts. That second source is the point. A provider that executes twice
and hands back the same receipt both times is the dangerous one, and comparing receipts
cannot see it.

What is deliberately out of scope here, because the specification has not decided it: what a
repeated id means when the *request* differs, how long an outcome must be remembered, and
whether it survives a restart or a replacement binding. Nothing below grades those.
"""

from __future__ import annotations

import asyncio
import time
from collections.abc import Awaitable, Callable
from dataclasses import replace
from typing import Protocol, runtime_checkable
from uuid import uuid4

from uap_core.conformance import ConformanceReport, VectorResult
from uap_core.model import ActionCall, ActionResult, ActionStatus
from uap_core.provider import UapProvider

#: How long a duplicate gets to arrive while the original is held open.
DEFAULT_SETTLE_SECONDS = 0.2
#: How long any single fixture invocation may take before the vector gives up on it.
DEFAULT_INVOKE_TIMEOUT_SECONDS = 5.0


class EffectHold:
    """Holds an execution open at the moment before its effect lands.

    A fixture that supports the concurrency vector returns one from
    :meth:`ReplayFixture.hold_effects` and awaits :meth:`at_effect` immediately before
    applying each effect. The suite watches arrivals and decides when to let go.
    """

    def __init__(self) -> None:
        self._reached = asyncio.Event()
        self._released = asyncio.Event()
        self.arrivals = 0

    async def at_effect(self) -> None:
        """Called by the fixture at the effect point; returns once the suite releases."""
        self.arrivals += 1
        self._reached.set()
        await self._released.wait()

    async def wait_reached(self, timeout: float) -> bool:
        try:
            await asyncio.wait_for(self._reached.wait(), timeout)
        except TimeoutError:
            return False
        return True

    def release(self) -> None:
        self._released.set()


@runtime_checkable
class ReplayFixture(Protocol):
    """A disposable world in which a mutation is safe to perform and its effects countable.

    Never implement this over a real application. The suite invokes :meth:`mutation` for real.
    """

    @property
    def provider(self) -> UapProvider:
        """The provider under test, bound to the disposable world."""
        ...

    def effect_count(self) -> int:
        """How many effects the world has seen, read from the world and not from a receipt."""
        ...

    def mutation(self, command_id: str) -> ActionCall:
        """A call that, as the world stands, completes and causes exactly one effect."""
        ...

    async def move_world(self) -> None:
        """Change the world so that evaluating :meth:`mutation` afresh would answer differently."""
        ...

    def blocked_call(self, command_id: str) -> ActionCall | None:
        """A mutation the provider currently refuses on a precondition, or None if it has none."""
        ...

    async def unblock(self) -> None:
        """Make the precondition :meth:`blocked_call` failed on true."""
        ...

    def hold_effects(self) -> EffectHold | None:
        """Arm a hold on the next effects, or None when the fixture cannot hold one open."""
        ...


FixtureFactory = Callable[[], ReplayFixture]
_Vector = Callable[["_Run"], Awaitable[VectorResult]]


class _Run:
    """One vector's fresh fixture plus the knobs every vector shares."""

    def __init__(self, fixture: ReplayFixture, settle: float, timeout: float) -> None:
        self.fixture = fixture
        self.settle = settle
        self.timeout = timeout

    async def invoke(self, call: ActionCall) -> ActionResult:
        return await asyncio.wait_for(self.fixture.provider.invoke(call), self.timeout)


def _same(first: ActionResult, second: ActionResult) -> bool:
    return first.to_dict() == second.to_dict()


async def _vector_one_effect(run: _Run) -> VectorResult:
    """Two identical submissions: one effect, and the second answer is the first receipt."""
    vector = "replay.one_effect"
    call = run.fixture.mutation(uuid4().hex)
    before = run.fixture.effect_count()
    first = await run.invoke(call)
    after_first = run.fixture.effect_count()
    # The positive control. A counter that never moves would let every check below pass.
    if first.status is not ActionStatus.COMPLETED or after_first != before + 1:
        return VectorResult(
            vector,
            False,
            f"fixture error: the mutation returned {first.status.value} and the effect count "
            f"moved by {after_first - before}, so there is nothing to grade a replay against",
        )
    second = await run.invoke(call)
    executed = run.fixture.effect_count() - before
    if executed != 1:
        return VectorResult(
            vector, False, f"the same command_id submitted twice caused {executed} effects"
        )
    if not _same(first, second):
        return VectorResult(vector, False, "the replay did not return the original result")
    return VectorResult(vector, True)


async def _vector_concurrent(run: _Run) -> VectorResult:
    """A duplicate arriving while the original is still open joins it instead of running."""
    vector = "replay.concurrent"
    hold = run.fixture.hold_effects()
    if hold is None:
        return VectorResult(vector, True, "the fixture cannot hold an execution open", skipped=True)
    call = run.fixture.mutation(uuid4().hex)
    before = run.fixture.effect_count()
    first = asyncio.ensure_future(run.fixture.provider.invoke(call))
    try:
        if not await hold.wait_reached(run.timeout):
            return VectorResult(
                vector, False, "fixture error: the first submission never reached its effect"
            )
        second = asyncio.ensure_future(run.fixture.provider.invoke(call))
        deadline = time.monotonic() + run.settle
        while time.monotonic() < deadline and hold.arrivals < 2 and not second.done():
            await asyncio.sleep(0.005)
        hold.release()
        results = await asyncio.wait_for(asyncio.gather(first, second), run.timeout)
    finally:
        hold.release()
        first.cancel()
    executed = run.fixture.effect_count() - before
    if executed != 1:
        return VectorResult(
            vector, False, f"two concurrent submissions of one command_id caused {executed} effects"
        )
    if results[0].status is not ActionStatus.COMPLETED or not _same(*results):
        return VectorResult(
            vector, False, "the two concurrent submissions did not resolve to one outcome"
        )
    return VectorResult(vector, True)


async def _vector_world_moved(run: _Run) -> VectorResult:
    """A replay returns what happened, not what would happen now."""
    vector = "replay.world_moved"
    call = run.fixture.mutation(uuid4().hex)
    first = await run.invoke(call)
    if first.status is not ActionStatus.COMPLETED:
        return VectorResult(
            vector, False, f"fixture error: the mutation returned {first.status.value}"
        )
    await run.fixture.move_world()
    # Control: the world really did move far enough to change a fresh answer.
    fresh = await run.invoke(replace(call, command_id=uuid4().hex))
    if _same_outcome_kind(first, fresh):
        return VectorResult(
            vector,
            False,
            "fixture error: after move_world a fresh evaluation still answers the same, so a "
            "replay cannot be told apart from a re-evaluation",
        )
    before = run.fixture.effect_count()
    second = await run.invoke(call)
    if run.fixture.effect_count() != before:
        return VectorResult(vector, False, "the replay executed again after the world moved")
    if not _same(first, second):
        return VectorResult(vector, False, "the replay was re-evaluated against the moved world")
    return VectorResult(vector, True)


def _same_outcome_kind(first: ActionResult, second: ActionResult) -> bool:
    first_code = first.error.code if first.error else None
    second_code = second.error.code if second.error else None
    return first.status is second.status and first_code is second_code


async def _vector_rejection_sticks(run: _Run) -> VectorResult:
    """A rejection is replayed even after its precondition comes true; a fresh id may succeed."""
    vector = "replay.rejection_sticks"
    command_id = uuid4().hex
    call = run.fixture.blocked_call(command_id)
    if call is None:
        return VectorResult(
            vector, True, "the fixture has no precondition to block on", skipped=True
        )
    before = run.fixture.effect_count()
    first = await run.invoke(call)
    if first.status is not ActionStatus.REJECTED or run.fixture.effect_count() != before:
        return VectorResult(
            vector,
            False,
            f"fixture error: the blocked call returned {first.status.value} rather than a "
            "rejection with no effect",
        )
    await run.fixture.unblock()
    second = await run.invoke(call)
    if run.fixture.effect_count() != before:
        return VectorResult(
            vector, False, "replaying a rejected command_id executed it once it became possible"
        )
    if not _same(first, second):
        return VectorResult(
            vector, False, "a rejected command_id got a different answer because the world moved"
        )
    # Control: the precondition really is true now, so the rejection above was a replay and
    # not simply the provider still refusing.
    fresh = await run.invoke(replace(call, command_id=uuid4().hex))
    if fresh.status is not ActionStatus.COMPLETED or run.fixture.effect_count() != before + 1:
        return VectorResult(
            vector,
            False,
            f"fixture error: after unblock a fresh command_id returned {fresh.status.value}, so "
            "the replayed rejection proves nothing",
        )
    return VectorResult(vector, True)


_VECTORS: tuple[_Vector, ...] = (
    _vector_one_effect,
    _vector_concurrent,
    _vector_world_moved,
    _vector_rejection_sticks,
)

#: Every id this suite reports, in order. A wire runner that cannot exercise one reports it
#: skipped under the same id rather than leaving it out.
REPLAY_VECTORS: tuple[str, ...] = (
    "replay.one_effect",
    "replay.concurrent",
    "replay.world_moved",
    "replay.rejection_sticks",
)


async def run_replay_conformance(
    make_fixture: FixtureFactory,
    *,
    settle_seconds: float = DEFAULT_SETTLE_SECONDS,
    invoke_timeout_seconds: float = DEFAULT_INVOKE_TIMEOUT_SECONDS,
) -> ConformanceReport:
    """Run every replay vector, each against a fresh fixture from ``make_fixture``.

    NOT safe against a live application: it performs the fixture's mutation. A skipped vector
    is reported as unproven by the returned report, never as a pass. A provider that raises or
    never answers a duplicate fails that vector, and the others still run.
    """
    report: ConformanceReport | None = None
    for vector_id, vector in zip(REPLAY_VECTORS, _VECTORS, strict=True):
        fixture = make_fixture()
        if report is None:
            report = ConformanceReport(provider=(await fixture.provider.describe()).provider)
        run = _Run(fixture, settle_seconds, invoke_timeout_seconds)
        try:
            result = await vector(run)
        except Exception as exc:  # noqa: BLE001 — a broken provider is a finding, not a crash
            result = VectorResult(vector_id, False, f"raised {type(exc).__name__}: {exc}")
        report.results.append(result)
    assert report is not None
    return report
