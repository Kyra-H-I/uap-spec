package uapconform

import (
	"fmt"
	"reflect"
)

// Replay conformance: one effect per command_id, proven against a DISPOSABLE fixture.
//
// The core run may not write, so its invoke.replay vector can only repeat a refusal — and a
// provider with no replay table at all passes that. Grading the real guarantee means
// performing a mutation, so this run is opt-in and needs a harness that exposes a throwaway
// world through the fixture requests below. They are a test-harness convention, not part of
// the protocol, and a harness in front of a real application must never implement them.
//
// Mirrors the reference suite's replay vectors, under the same ids. The concurrent vector is
// reported as not exercised: this runner sends one request at a time, and whether a provider
// must accept overlapping requests on one connection is not something the draft decides.
const (
	TypeFixtureReset       = "fixture.reset_request"
	TypeFixtureEffectCount = "fixture.effect_count_request"
	TypeFixtureMutation    = "fixture.mutation_request"
	TypeFixtureBlockedCall = "fixture.blocked_call_request"
	TypeFixtureMoveWorld   = "fixture.move_world_request"
	TypeFixtureUnblock     = "fixture.unblock_request"
)

// ReplayRefusalOnly is the detail every passing invoke.replay carries, word for word the
// reference suite's, so the pass is never quoted as evidence a repeated mutation ran once.
const ReplayRefusalOnly = "refusal path only: a repeated mutation was not exercised (run the replay fixture suite)"

type replayRun struct{ peer Peer }

func (r *replayRun) fixture(reqType string, body map[string]any) (map[string]any, error) {
	reply, err := r.peer.Call(reqType, body)
	if err != nil {
		return nil, err
	}
	if asMap(reply["error"]) != nil {
		return nil, fmt.Errorf("the harness does not implement %s", reqType)
	}
	return reply, nil
}

func (r *replayRun) effects() (int, error) {
	reply, err := r.fixture(TypeFixtureEffectCount, map[string]any{})
	if err != nil {
		return 0, err
	}
	count, ok := reply["count"].(float64)
	if !ok {
		return 0, fmt.Errorf("%s returned no numeric count", TypeFixtureEffectCount)
	}
	return int(count), nil
}

// call fetches an invoke body from the fixture; nil means the fixture has none to offer.
func (r *replayRun) call(reqType, commandID string) (map[string]any, error) {
	reply, err := r.fixture(reqType, map[string]any{"command_id": commandID})
	if err != nil {
		return nil, err
	}
	return asMap(reply["call"]), nil
}

// mutation fetches the call every replay is graded on. A harness that offers none has nothing
// to grade, which must not read as a provider that refused an empty command.
func (r *replayRun) mutation() (map[string]any, error) {
	call, err := r.call(TypeFixtureMutation, newID())
	if err == nil && call == nil {
		return nil, fmt.Errorf("%s returned no call", TypeFixtureMutation)
	}
	return call, err
}

// invoke returns the parsed result and the reply body with its transport fields removed, so
// two replies to one command can be compared as receipts.
func (r *replayRun) invoke(body map[string]any) (actionResult, map[string]any, error) {
	reply, err := r.peer.Call(TypeInvoke, body)
	if err != nil {
		return actionResult{}, nil, err
	}
	receipt := make(map[string]any, len(reply))
	for key, value := range reply {
		if key != "id" && key != "type" {
			receipt[key] = value
		}
	}
	return parseActionResult(reply), receipt, nil
}

func withCommandID(body map[string]any, commandID string) map[string]any {
	out := make(map[string]any, len(body))
	for key, value := range body {
		out[key] = value
	}
	out["command_id"] = commandID
	return out
}

// RunReplay runs the replay vectors, each after a fixture reset. NOT safe against a live
// application. An error means the fixture could not be driven at all.
func RunReplay(peer Peer) ([]VectorResult, error) {
	run := &replayRun{peer: peer}
	var results []VectorResult
	for _, vector := range []func(*replayRun) (VectorResult, error){
		replayOneEffect, replayConcurrent, replayWorldMoved, replayRejectionSticks,
	} {
		if _, err := run.fixture(TypeFixtureReset, map[string]any{}); err != nil {
			return nil, err
		}
		result, err := vector(run)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func replayOneEffect(r *replayRun) (VectorResult, error) {
	const id = "replay.one_effect"
	call, err := r.mutation()
	if err != nil {
		return VectorResult{}, err
	}
	before, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	first, firstReceipt, err := r.invoke(call)
	if err != nil {
		return VectorResult{}, err
	}
	afterFirst, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	// The positive control: a counter that never moves would let every check below pass.
	if first.Status != StatusCompleted || afterFirst != before+1 {
		return fail(id, fmt.Sprintf(
			"fixture error: the mutation returned %s and the effect count moved by %d, so there is nothing to grade a replay against",
			first.Status, afterFirst-before)), nil
	}
	_, secondReceipt, err := r.invoke(call)
	if err != nil {
		return VectorResult{}, err
	}
	after, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	if after-before != 1 {
		return fail(id, fmt.Sprintf(
			"the same command_id submitted twice caused %d effects", after-before)), nil
	}
	if !reflect.DeepEqual(firstReceipt, secondReceipt) {
		return fail(id, "the replay did not return the original result"), nil
	}
	return pass(id), nil
}

func replayConcurrent(_ *replayRun) (VectorResult, error) {
	return skip("replay.concurrent",
		"this runner sends one request at a time, so overlapping submissions were not exercised"), nil
}

func replayWorldMoved(r *replayRun) (VectorResult, error) {
	const id = "replay.world_moved"
	call, err := r.mutation()
	if err != nil {
		return VectorResult{}, err
	}
	first, firstReceipt, err := r.invoke(call)
	if err != nil {
		return VectorResult{}, err
	}
	if first.Status != StatusCompleted {
		return fail(id, fmt.Sprintf("fixture error: the mutation returned %s", first.Status)), nil
	}
	if _, err := r.fixture(TypeFixtureMoveWorld, map[string]any{}); err != nil {
		return VectorResult{}, err
	}
	// Control: the world really did move far enough to change a fresh answer.
	fresh, _, err := r.invoke(withCommandID(call, newID()))
	if err != nil {
		return VectorResult{}, err
	}
	if fresh.Status == first.Status && fresh.ErrorCode == first.ErrorCode {
		return fail(id, "fixture error: after move_world a fresh evaluation still answers the same, "+
			"so a replay cannot be told apart from a re-evaluation"), nil
	}
	before, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	_, secondReceipt, err := r.invoke(call)
	if err != nil {
		return VectorResult{}, err
	}
	after, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	if after != before {
		return fail(id, "the replay executed again after the world moved"), nil
	}
	if !reflect.DeepEqual(firstReceipt, secondReceipt) {
		return fail(id, "the replay was re-evaluated against the moved world"), nil
	}
	return pass(id), nil
}

func replayRejectionSticks(r *replayRun) (VectorResult, error) {
	const id = "replay.rejection_sticks"
	call, err := r.call(TypeFixtureBlockedCall, newID())
	if err != nil {
		return VectorResult{}, err
	}
	if call == nil {
		return skip(id, "the fixture has no precondition to block on"), nil
	}
	before, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	first, firstReceipt, err := r.invoke(call)
	if err != nil {
		return VectorResult{}, err
	}
	afterFirst, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	if first.Status != StatusRejected || afterFirst != before {
		return fail(id, fmt.Sprintf(
			"fixture error: the blocked call returned %s rather than a rejection with no effect",
			first.Status)), nil
	}
	if _, err := r.fixture(TypeFixtureUnblock, map[string]any{}); err != nil {
		return VectorResult{}, err
	}
	_, secondReceipt, err := r.invoke(call)
	if err != nil {
		return VectorResult{}, err
	}
	afterReplay, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	if afterReplay != before {
		return fail(id, "replaying a rejected command_id executed it once it became possible"), nil
	}
	if !reflect.DeepEqual(firstReceipt, secondReceipt) {
		return fail(id, "a rejected command_id got a different answer because the world moved"), nil
	}
	// Control: the precondition really is true now, so the rejection above was a replay and
	// not simply the provider still refusing.
	fresh, _, err := r.invoke(withCommandID(call, newID()))
	if err != nil {
		return VectorResult{}, err
	}
	afterFresh, err := r.effects()
	if err != nil {
		return VectorResult{}, err
	}
	if fresh.Status != StatusCompleted || afterFresh != before+1 {
		return fail(id, fmt.Sprintf(
			"fixture error: after unblock a fresh command_id returned %s, so the replayed rejection proves nothing",
			fresh.Status)), nil
	}
	return pass(id), nil
}
