package uapconform

import (
	"fmt"
	"testing"
)

// replayWorld is a disposable fixture peer: an outbox that counts effects, a basis that can
// move, and a read-only switch. Each flag breaks exactly one property of an otherwise correct
// provider, so "the suite catches X" is shown against the realistic case.
type replayWorld struct {
	noTable          bool // evaluates every submission from scratch
	sameReceipt      bool // executes twice but returns the first receipt
	forgetRejections bool // remembers completions, re-evaluates refusals
	deadCounter      bool // the effect counter never moves
	noMutation       bool // the fixture offers no call to repeat
	noFixture        bool // answers fixture requests like a harness that lacks them

	effects  int
	basis    int
	readOnly bool
	outcomes map[string]map[string]any
}

func (w *replayWorld) Call(reqType string, body map[string]any) (map[string]any, error) {
	if w.noFixture && reqType != TypeInvoke {
		return map[string]any{"error": map[string]any{"code": CodeUnsupported}}, nil
	}
	switch reqType {
	case TypeFixtureReset:
		*w = replayWorld{noTable: w.noTable, sameReceipt: w.sameReceipt,
			forgetRejections: w.forgetRejections, deadCounter: w.deadCounter, noMutation: w.noMutation,
			basis: 1, outcomes: map[string]map[string]any{}}
		return map[string]any{}, nil
	case TypeFixtureEffectCount:
		if w.deadCounter {
			return map[string]any{"count": float64(0)}, nil
		}
		return map[string]any{"count": float64(w.effects)}, nil
	case TypeFixtureBlockedCall:
		w.readOnly = true
		fallthrough
	case TypeFixtureMutation:
		if w.noMutation {
			return map[string]any{"call": nil}, nil
		}
		return map[string]any{"call": map[string]any{
			"action": fakeSend, "command_id": body["command_id"], "basis": float64(w.basis),
		}}, nil
	case TypeFixtureMoveWorld:
		w.basis++
		return map[string]any{}, nil
	case TypeFixtureUnblock:
		w.readOnly = false
		return map[string]any{}, nil
	case TypeInvoke:
		return w.invoke(body), nil
	}
	return nil, fmt.Errorf("replayWorld: unexpected %s", reqType)
}

func (w *replayWorld) invoke(body map[string]any) map[string]any {
	commandID := asString(body["command_id"])
	remembered, seen := w.outcomes[commandID]
	if seen && !w.noTable && !w.sameReceipt {
		return remembered
	}
	outcome := w.execute(body, commandID)
	if seen && w.sameReceipt {
		return remembered
	}
	if !(w.forgetRejections && asString(outcome["status"]) == StatusRejected) {
		w.outcomes[commandID] = outcome
	}
	return outcome
}

func (w *replayWorld) execute(body map[string]any, commandID string) map[string]any {
	switch {
	case w.readOnly:
		return result(commandID, StatusRejected, CodePreconditionFailed)
	case body["basis"] != float64(w.basis):
		return result(commandID, StatusRejected, CodeStaleReference)
	}
	w.effects++
	out := result(commandID, StatusCompleted, "")
	out["revision_after"] = fmt.Sprintf("operation-%d", w.effects)
	return out
}

func replayOutcomes(t *testing.T, world *replayWorld) map[string]string {
	t.Helper()
	results, err := RunReplay(world)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, res := range results {
		out[res.ID] = res.Outcome
	}
	return out
}

func TestReplayPassesAnHonestFixtureAndSaysWhatItDidNotExercise(t *testing.T) {
	got := replayOutcomes(t, &replayWorld{})
	want := map[string]string{
		"replay.one_effect": "passed", "replay.concurrent": "skipped",
		"replay.world_moved": "passed", "replay.rejection_sticks": "passed",
	}
	for id, outcome := range want {
		if got[id] != outcome {
			t.Errorf("%s: got %q, want %q", id, got[id], outcome)
		}
	}
}

func TestReplayCatchesEachBrokenProperty(t *testing.T) {
	cases := []struct {
		name   string
		world  *replayWorld
		failed []string
	}{
		{"no replay table", &replayWorld{noTable: true},
			[]string{"replay.one_effect", "replay.world_moved", "replay.rejection_sticks"}},
		{"same receipt, two effects", &replayWorld{sameReceipt: true}, []string{"replay.one_effect"}},
		{"re-evaluated rejection", &replayWorld{forgetRejections: true}, []string{"replay.rejection_sticks"}},
		{"dead effect counter", &replayWorld{deadCounter: true}, []string{"replay.one_effect"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := replayOutcomes(t, tc.world)
			for _, id := range tc.failed {
				if got[id] != "failed" {
					t.Errorf("%s: got %q, want failed", id, got[id])
				}
			}
		})
	}
}

func TestReplayAgainstAHarnessWithoutTheFixtureIsAnErrorNotAPass(t *testing.T) {
	if _, err := RunReplay(&replayWorld{noFixture: true}); err == nil {
		t.Fatal("a harness with no fixture requests was graded")
	}
}

func TestReplayWithNoMutationToRepeatIsAnErrorNotAVerdict(t *testing.T) {
	if _, err := RunReplay(&replayWorld{noMutation: true}); err == nil {
		t.Fatal("a fixture with nothing to repeat was graded")
	}
}

func TestCoreReplayPassSaysItOnlyRepeatedARefusal(t *testing.T) {
	report, err := RunCore(&fakeProvider{})
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range report.Results {
		if res.ID == "invoke.replay" && res.Detail != ReplayRefusalOnly {
			t.Fatalf("invoke.replay detail = %q", res.Detail)
		}
	}
}
