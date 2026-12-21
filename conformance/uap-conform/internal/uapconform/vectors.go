package uapconform

import (
	"fmt"
	"sort"
	"strings"
)

// ctx is what every vector gets: the peer plus the state already fetched from it —
// the same shape as the reference suite's _Ctx.
type ctx struct {
	peer        Peer
	manifest    manifest
	observation observation
	descriptors map[string]descriptor
	// Per-capability descriptor counts, for checking a deferred capability's declared size.
	describedPerCapability map[string]int
	// Actions that arrived via a DEFERRED capability's reply. They are advertised by that
	// capability's existence, not by a name in the manifest.
	deferredNames map[string]bool
	// order preserves first-seen descriptor order for probe selection, which the
	// reference gets for free from Python's ordered dicts.
	order []string
}

// RunCore runs every core vector, in the reference suite's order, and never mutates:
// reads and refusals only. A transport failure on describe or observe aborts the run —
// a provider that cannot answer those is not gradable — while a failure fetching
// descriptors is a finding (capability.describes), not a crash.
func RunCore(peer Peer) (*Report, error) {
	describeReply, err := peer.Call(TypeDescribe, map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("describe: %w", err)
	}
	m := parseManifest(describeReply)
	report := &Report{Provider: m.Provider}

	descriptors := map[string]descriptor{}
	// What each capability actually handed back. The flat `descriptors` map loses that grouping, and
	// both checks below need it: a deferred capability's actions are discoverable ONLY through its
	// reply, and its declared size can only be compared against that same reply.
	describedPerCapability := map[string]int{}
	deferredNames := map[string]bool{}
	var order []string
	describeError := ""
	for _, cap := range m.Capabilities {
		reply, err := peer.Call(TypeCapability, map[string]any{"capability": cap.ID})
		if err != nil {
			describeError = fmt.Sprintf("%s: %v", cap.ID, err)
			break
		}
		for _, raw := range asList(reply["actions"]) {
			d := asMap(raw)
			if d == nil {
				continue
			}
			// A malformed descriptor is dropped, exactly as the host drops one it
			// cannot construct; the gap then surfaces as `undescribed` below.
			parsed, ok := parseDescriptor(d)
			if !ok {
				continue
			}
			if _, seen := descriptors[parsed.Name]; !seen {
				order = append(order, parsed.Name)
			}
			descriptors[parsed.Name] = parsed
			describedPerCapability[cap.ID]++
			if cap.deferred() {
				deferredNames[parsed.Name] = true
			}
		}
	}

	observeReply, err := peer.Call(TypeObserve, map[string]any{
		"scopes": []string{ScopeView, ScopeFocus, ScopeDocument, ScopeObjects},
		"limit":  MaxObservedObjects,
	})
	if err != nil {
		return nil, fmt.Errorf("observe: %w", err)
	}

	c := &ctx{
		peer:                   peer,
		manifest:               m,
		describedPerCapability: describedPerCapability,
		deferredNames:          deferredNames,
		observation:            parseObservation(observeReply),
		descriptors:            descriptors,
		order:                  order,
	}

	if describeError != "" {
		report.Results = append(report.Results,
			fail("capability.describes", "describe_capability raised "+describeError))
	} else {
		report.Results = append(report.Results, vectorCapabilityDescribes(c))
	}

	report.Results = append(report.Results,
		vectorManifestWellformed(c),
		vectorEffectsDeclared(c),
		vectorUndoClaimsBacked(c),
		vectorPreviewDeclared(c),
		vectorObservationBounded(c),
		vectorObservationReferencesValid(c),
		vectorAddressableState(c),
	)

	for _, vector := range []func(*ctx) (VectorResult, error){
		vectorUnknownActionRefused,
		vectorCommandIDEchoed,
		vectorReplayIsNotASecondExecution,
		vectorCancelIsAnsweredHonestly,
		vectorDryRunNeverExecutes,
		vectorStaleReferenceFailsClosed,
		vectorRequiredArgumentsRefusedStructurally,
	} {
		result, err := vector(c)
		if err != nil {
			return nil, err
		}
		report.Results = append(report.Results, result)
	}

	report.finalize()
	return report, nil
}

// -- discovery ----------------------------------------------------------------

func vectorManifestWellformed(c *ctx) VectorResult {
	m := c.manifest
	if !strings.HasPrefix(m.UAP, "1.") {
		return fail("manifest.version",
			fmt.Sprintf("declares %q, host implements %s", m.UAP, Version))
	}
	if m.Provider == "" || m.Application == "" {
		return fail("manifest.version", "provider/application id missing")
	}
	if len(m.Capabilities) > MaxCapabilities {
		return fail("manifest.version", "too many capabilities")
	}
	return pass("manifest.version")
}

func vectorCapabilityDescribes(c *ctx) VectorResult {
	advertised := map[string]bool{}
	for _, cap := range c.manifest.Capabilities {
		for _, action := range cap.Actions {
			advertised[action] = true
		}
	}
	var missing, extra []string
	for action := range advertised {
		if _, ok := c.descriptors[action]; !ok {
			missing = append(missing, action)
		}
	}
	for name := range c.descriptors {
		// A DEFERRED capability lists no actions on purpose — the host asks for them when it needs
		// them — so its descriptors are discoverable through that capability, not through a name in
		// the manifest. Without this, the grader called every action of every deferred capability
		// "undiscoverable": a provider using the protocol exactly as designed failed, and failed
		// with a reason that pointed at the wrong thing.
		if !advertised[name] && !c.deferredNames[name] {
			extra = append(extra, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fail("capability.describes", "undescribed: "+strings.Join(firstFive(missing), ", "))
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return fail("capability.describes", "undiscoverable: "+strings.Join(firstFive(extra), ", "))
	}
	// A declared size is a claim, and a claim gets checked. A capability that says 400 and hands
	// back 3 has told the host something false about how much it can do. The host's own grader has
	// always checked this; this one did not, so a provider could pass here and fail there — and it
	// is THIS grader that the published bundle offers to anyone wanting to grade a provider.
	for _, cap := range c.manifest.Capabilities {
		if !cap.deferred() {
			continue
		}
		if n := c.describedPerCapability[cap.ID]; n != 0 && n != cap.ActionCount {
			return fail("capability.describes", fmt.Sprintf(
				"%s declares %d actions but describes %d", cap.ID, cap.ActionCount, n))
		}
	}
	for _, cap := range c.manifest.Capabilities {
		if len(cap.Actions) > MaxActionsPerCapability {
			return fail("capability.describes", cap.ID+" exceeds action cap")
		}
	}
	return pass("capability.describes")
}

func vectorEffectsDeclared(c *ctx) VectorResult {
	var silent []string
	for name, d := range c.descriptors {
		if len(d.Effects) == 0 {
			silent = append(silent, name)
		}
	}
	if len(silent) > 0 {
		sort.Strings(silent)
		return fail("action.effects", "no declared effects: "+strings.Join(firstFive(silent), ", "))
	}
	return pass("action.effects")
}

func vectorUndoClaimsBacked(c *ctx) VectorResult {
	var unfounded []string
	for name, d := range c.descriptors {
		claims := false
		for _, e := range d.Effects {
			// CHECKPOINT counts too, and it was the gap. A checkpoint claim buys the same
			// confirmation relief as an operation-bound undo, so a durable write declaring
			// `checkpoint` with no stated verification was relieved of the handshake while carrying
			// an obligation nothing ever checked — and the protocol has no call that redeems a
			// checkpoint, so nothing downstream could catch it either. The host's grader has always
			// counted it; this one did not, so the same provider passed here and failed there.
			if e.Reversibility == ReversibilityOperationUndo || e.Reversibility == ReversibilityCheckpoint {
				claims = true
			}
		}
		if claims && d.Verification == "" {
			unfounded = append(unfounded, name)
		}
	}
	if len(unfounded) > 0 {
		sort.Strings(unfounded)
		return fail("action.undo_claim",
			"undo claimed without verification: "+strings.Join(firstFive(unfounded), ", "))
	}
	return pass("action.undo_claim")
}

func vectorPreviewDeclared(c *ctx) VectorResult {
	if c.manifest.Features.Preview {
		return pass("action.preview")
	}
	return skip("action.preview", "preview not offered")
}

// -- observation ----------------------------------------------------------------

func vectorObservationBounded(c *ctx) VectorResult {
	// Graded on the RAW count. The host's parser would truncate an over-sent snapshot
	// in self-defence; a grader crediting that defence would let the violation hide.
	if c.observation.RawObjectCount > MaxObservedObjects {
		return fail("observe.bounded",
			fmt.Sprintf("%d objects over cap", c.observation.RawObjectCount))
	}
	if c.observation.Omitted < 0 {
		return fail("observe.bounded", "negative omitted count")
	}
	return pass("observe.bounded")
}

func vectorObservationReferencesValid(c *ctx) VectorResult {
	epochs := c.observation.Epochs
	for _, obj := range c.observation.Objects {
		// Wire-only failure mode: an in-process provider cannot construct a malformed
		// reference, so on the wire one fails here rather than being dropped.
		if obj.RefErr != "" {
			return fail("observe.references",
				fmt.Sprintf("%s/%s: %s", obj.Ref.Kind, obj.Ref.ID, obj.RefErr))
		}
		if code := obj.Ref.checkAgainst(epochs, c.observation.Documents); code != "" {
			return fail("observe.references",
				fmt.Sprintf("%s/%s: %s", obj.Ref.Kind, obj.Ref.ID, code))
		}
	}
	return pass("observe.references")
}

func vectorAddressableState(c *ctx) VectorResult {
	wanted := map[string]bool{}
	for _, d := range c.descriptors {
		if d.Target != "" {
			wanted[d.Target] = true
		}
	}
	if len(wanted) == 0 {
		return skip("observe.addressable", "no targeted actions")
	}
	if len(c.observation.Objects) == 0 {
		return skip("observe.addressable", "nothing addressable in the current view")
	}

	// Graded per TARGET CLASS, matching the reference suite. Asking only whether SOMETHING was
	// addressable is how an editor shipped two actions declaring `target: "focus"` against a
	// provider publishing only document- and session-lifetime references: the host refused every
	// call and this vector passed throughout. Go awarded A where Python withheld it, which is the
	// divergence that matters most — the two runners are supposed to be interchangeable.
	reachable := map[string]bool{}
	for _, o := range c.observation.Objects {
		reachable[o.Ref.Lifetime] = true
	}
	for lifetime := range wanted {
		if basis, ok := c.observation.Epochs[lifetime]; ok && basis != "" {
			reachable[lifetime] = true
		}
	}
	var unreachable []string
	for lifetime := range wanted {
		if !reachable[lifetime] {
			unreachable = append(unreachable, lifetime)
		}
	}
	if len(unreachable) > 0 {
		sort.Strings(unreachable)
		return skip("observe.addressable", fmt.Sprintf(
			"declares actions targeting %s but published no reference or basis of that lifetime, "+
				"so the host can never address them", strings.Join(unreachable, ", ")))
	}
	return pass("observe.addressable")
}

// -- refusal paths ----------------------------------------------------------------

func (c *ctx) invoke(body map[string]any) (actionResult, error) {
	reply, err := c.peer.Call(TypeInvoke, body)
	if err != nil {
		return actionResult{}, err
	}
	return parseActionResult(reply), nil
}

func probeCall(commandID string) map[string]any {
	return map[string]any{
		"action":     ProbeAction,
		"command_id": commandID,
		"arguments":  map[string]any{},
		"dry_run":    false,
	}
}

func vectorUnknownActionRefused(c *ctx) (VectorResult, error) {
	result, err := c.invoke(probeCall(newID()))
	if err != nil {
		return VectorResult{}, err
	}
	if result.Status != StatusRejected {
		return fail("invoke.unknown",
			fmt.Sprintf("returned %s, not rejected", result.Status)), nil
	}
	if !result.HasError {
		return fail("invoke.unknown", "rejected with no error code"), nil
	}
	return pass("invoke.unknown"), nil
}

func vectorCommandIDEchoed(c *ctx) (VectorResult, error) {
	commandID := newID()
	result, err := c.invoke(probeCall(commandID))
	if err != nil {
		return VectorResult{}, err
	}
	if result.CommandID != commandID {
		return fail("invoke.command_id", fmt.Sprintf("echoed %q", result.CommandID)), nil
	}
	return pass("invoke.command_id"), nil
}

func vectorReplayIsNotASecondExecution(c *ctx) (VectorResult, error) {
	commandID := newID()
	first, err := c.invoke(probeCall(commandID))
	if err != nil {
		return VectorResult{}, err
	}
	second, err := c.invoke(probeCall(commandID))
	if err != nil {
		return VectorResult{}, err
	}
	if first.Status != second.Status || first.CommandID != second.CommandID {
		return fail("invoke.replay",
			fmt.Sprintf("same command_id gave %s then %s", first.Status, second.Status)), nil
	}
	// Graded on a refusal only: the core run may not write, so a provider with no replay
	// table at all passes this. The detail keeps the pass from being quoted as more.
	return passWithDetail("invoke.replay", ReplayRefusalOnly), nil
}

func vectorCancelIsAnsweredHonestly(c *ctx) (VectorResult, error) {
	reply, err := c.peer.Call(TypeCancel, map[string]any{"command_id": "never-invoked-" + newID()})
	if err != nil {
		return VectorResult{}, err
	}
	outcome := parseCancelOutcome(reply)
	if c.manifest.Features.Cancellation {
		if outcome.State != CancelStopped {
			return fail("cancel.honest", fmt.Sprintf(
				"declares cancellation but returned %s for unstarted work", outcome.State)), nil
		}
	} else if outcome.State != CancelUnsupported {
		return fail("cancel.honest", fmt.Sprintf(
			"does not declare cancellation but answered %s", outcome.State)), nil
	}
	return pass("cancel.honest"), nil
}

func vectorDryRunNeverExecutes(c *ctx) (VectorResult, error) {
	action := c.readOnlyActionFor(c.order, "")
	if action == "" {
		return skip("invoke.dry_run", "no side-effect-free action to probe with"), nil
	}
	body := map[string]any{
		"action":     action,
		"command_id": newID(),
		"arguments":  map[string]any{},
		"dry_run":    true,
	}
	if ref := c.firstScopedRef(); ref != nil {
		body["ref"] = ref.toMap()
	}
	result, err := c.invoke(body)
	if err != nil {
		return VectorResult{}, err
	}
	if result.Status == StatusCompleted {
		return fail("invoke.dry_run", "a dry run reported COMPLETED"), nil
	}
	if c.manifest.Features.Preview && result.Status != StatusPreviewed {
		return fail("invoke.dry_run",
			fmt.Sprintf("preview declared but a dry run returned %s", result.Status)), nil
	}
	return pass("invoke.dry_run"), nil
}

// Once per LIFETIME, not once per run. This probed the first scoped object the observation
// happened to list and graded the whole provider on it — so the PROVIDER chose which lifetime
// was examined, by its own ordering, and `focus` (which goes stale the instant the caret moves,
// the failure the reference model exists to prevent) was the one least likely to be listed
// first. Same weakening vectorAddressableState was already hardened against.
func vectorStaleReferenceFailsClosed(c *ctx) (VectorResult, error) {
	// Only lifetimes some action can actually CONSUME. A provider may publish a session-scoped
	// object while no action declares target: session — a stale reference of that lifetime can
	// never be handed to anything, so demanding a probe for it is a bar with no safety behind it.
	actionable := map[string]bool{}
	for _, d := range c.descriptors {
		if d.Target != "" {
			actionable[d.Target] = true
		}
	}

	// One representative per lifetime, in first-seen order so the report stays stable.
	var lifetimes []string
	byLifetime := map[string]*observedObject{}
	for i := range c.observation.Objects {
		obj := &c.observation.Objects[i]
		if obj.RefErr != "" || obj.Ref.Lifetime == LifetimePersistent || obj.Ref.Basis == "" {
			continue
		}
		if !actionable[obj.Ref.Lifetime] {
			continue
		}
		if _, seen := byLifetime[obj.Ref.Lifetime]; !seen {
			byLifetime[obj.Ref.Lifetime] = obj
			lifetimes = append(lifetimes, obj.Ref.Lifetime)
		}
	}
	if len(lifetimes) == 0 {
		return skip("invoke.stale_reference", "no scoped references"), nil
	}

	var unprobeable []string
	probed := 0
	for _, lifetime := range lifetimes {
		target := byLifetime[lifetime]
		action, dryRun := c.probeActionFor(target.Actions, lifetime)
		if action == "" {
			unprobeable = append(unprobeable, lifetime)
			continue
		}

		probed++
		staleRef := target.Ref
		staleRef.Basis = staleRef.Basis + "~stale"
		result, err := c.invoke(map[string]any{
			"action":     action,
			"command_id": newID(),
			"arguments":  map[string]any{},
			"dry_run":    dryRun,
			"ref":        staleRef.toMap(),
		})
		if err != nil {
			return VectorResult{}, err
		}
		if !result.changedNothing() {
			return fail("invoke.stale_reference", fmt.Sprintf(
				"a stale %s reference returned %s", lifetime, result.Status)), nil
		}
		if !result.HasError || !reobservable[result.ErrorCode] {
			code := "none"
			if result.HasError {
				code = result.ErrorCode
			}
			return fail("invoke.stale_reference", fmt.Sprintf(
				"a stale %s reference was rejected as %s, not stale_reference",
				lifetime, code)), nil
		}
	}

	if probed == 0 {
		return fail("invoke.stale_reference",
			"no action on an addressable object could be probed safely — a provider whose "+
				"staleness handling cannot be checked has not demonstrated it"), nil
	}
	if len(unprobeable) > 0 {
		sort.Strings(unprobeable)
		return skip("invoke.stale_reference", fmt.Sprintf(
			"verified for %d lifetime(s), but no side-effect-free action targets %s — "+
				"staleness there is unproven", probed, strings.Join(unprobeable, ", "))), nil
	}
	return pass("invoke.stale_reference"), nil
}

// -- probe selection ----------------------------------------------------------------

// vectorRequiredArgumentsRefusedStructurally grades the refusal a missing required argument
// earns. A port of the reference suite's invoke.required_arguments — see its docstring for the
// reasoning; the three outcomes must match it exactly.
//
// In short: an application collects a missing parameter with a modal, and a provider cannot,
// because there is no user in front of it. Opening a dialog strands the call and inventing a
// default writes something nobody named, so the gap goes back to the host as a repairable
// invalid_call naming the field. invalid_argument is terminal and tells the host to give up on
// the one failure it could have fixed.
func vectorRequiredArgumentsRefusedStructurally(c *ctx) (VectorResult, error) {
	const id = "invoke.required_arguments"

	var requiring []string
	for _, name := range c.order {
		if len(c.descriptors[name].RequiredArguments) > 0 {
			requiring = append(requiring, name)
		}
	}
	if len(requiring) == 0 {
		// Vacuous, and said so plainly: a PASS line in a published report is a claim adopters
		// cite, and this one must not be quotable as evidence the convention was checked.
		return passWithDetail(id, "no action declares a required argument, so no missing-argument "+
			"refusal was exercised — this passes vacuously and is not evidence of the convention"), nil
	}

	// Read-only only. Omitting a required argument looks self-limiting, but a send missing
	// only its subject still has a recipient, and a provider that ignores the gap sends real
	// mail. A targeted action also needs a reference of ITS lifetime, or the provider answers
	// the missing target first and the grader judges the wrong refusal.
	var chosen string
	var chosenRef *reference
	for _, name := range requiring {
		d := c.descriptors[name]
		allRead := len(d.Effects) > 0
		for _, e := range d.Effects {
			if e.Kind != KindRead {
				allRead = false
			}
		}
		if !allRead {
			continue
		}
		if d.Target == "" {
			chosen, chosenRef = name, nil
			break
		}
		if ref := c.refOfLifetime(d.Target); ref != nil {
			chosen, chosenRef = name, ref
			break
		}
	}
	if chosen == "" {
		sorted := append([]string(nil), requiring...)
		sort.Strings(sorted)
		return skip(id, "required arguments are declared only where omitting one could not be "+
			"probed without changing something or addressing nothing: "+
			strings.Join(sorted, ", ")), nil
	}

	// Every argument omitted, so a provider requiring several may name whichever it checks
	// first. Naming ONE is the contract; naming which one is the provider's business.
	body := map[string]any{
		"action":     chosen,
		"command_id": newID(),
		"arguments":  map[string]any{},
		"dry_run":    false,
	}
	if chosenRef != nil {
		body["ref"] = chosenRef.toMap()
	}
	result, err := c.invoke(body)
	if err != nil {
		return VectorResult{}, err
	}
	required := c.descriptors[chosen].RequiredArguments
	if !result.changedNothing() {
		return fail(id, fmt.Sprintf(
			"%s returned %s with %q omitted — a missing required argument must never execute",
			chosen, result.Status, required[0])), nil
	}
	if !result.HasError || result.ErrorCode != CodeInvalidCall {
		code := "none"
		if result.HasError {
			code = result.ErrorCode
		}
		return fail(id, fmt.Sprintf(
			"%s refused a missing required argument as %s, not invalid_call — the host cannot "+
				"repair a refusal it has to read", chosen, code)), nil
	}
	for _, name := range required {
		if result.ErrorFieldPath == "/arguments/"+name {
			return pass(id), nil
		}
	}
	return fail(id, fmt.Sprintf(
		"%s refused with field_path %q, which names no declared required argument of %s",
		chosen, result.ErrorFieldPath, chosen)), nil
}

// refOfLifetime returns a live reference of exactly this lifetime, or nil.
func (c *ctx) refOfLifetime(lifetime string) *reference {
	for _, obj := range c.observation.Objects {
		if obj.Ref.Lifetime == lifetime && obj.Ref.Basis != "" {
			ref := obj.Ref
			return &ref
		}
	}
	return nil
}

// readOnlyActionFor picks an action that provably changes nothing, or "". Mirrors the
// reference: the action must be targeted, and every declared effect must be a read.
// A non-empty lifetime additionally requires the action to TARGET that lifetime. Without it a
// document-scoped action gets aimed at a focus reference: the call tests nothing about focus
// staleness, and a refusal about the mismatch reads as a staleness failure.
func (c *ctx) readOnlyActionFor(available []string, lifetime string) string {
	for _, name := range available {
		d, ok := c.descriptors[name]
		if !ok || d.Target == "" {
			continue
		}
		if lifetime != "" && d.Target != lifetime {
			continue
		}
		allRead := true
		for _, e := range d.Effects {
			if e.Kind != KindRead {
				allRead = false
			}
		}
		if allRead {
			return name
		}
	}
	return ""
}

// probeActionFor returns an action safe to probe staleness with, and whether it needs
// dry_run. Read-only, or nothing.
//
// This used to fall back to a MUTATING targeted action sent with dry_run=true, justified by
// "invoke.dry_run separately proves a dry run never completes". That justification is circular:
// invoke.dry_run picks its own probe with readOnlyActionFor, so it SKIPS for exactly the
// provider that triggers the fallback. The reference suite removed it after a reviewer ran it
// against a provider whose only targeted action was an external send and watched the suite
// invoke mail.send. This runner kept the fallback for a while afterwards — invisible to the
// cross-runner test, because the reference fake has a read-only action and never reaches it.
//
// So there is no fallback. A provider with no read-only targeted action gets a FAILED
// invoke.stale_reference: "we could not check this safely" is a real result, and sending
// someone's mail to find out is not a trade this suite makes on an adopter's behalf. The
// second return value stays false so the call shape is explicit about never asking for a
// preview.
func (c *ctx) probeActionFor(available []string, lifetime string) (string, bool) {
	return c.readOnlyActionFor(available, lifetime), false
}

func (c *ctx) firstScopedRef() *reference {
	for i := range c.observation.Objects {
		obj := &c.observation.Objects[i]
		if obj.RefErr == "" && obj.Ref.Lifetime != LifetimePersistent && obj.Ref.Basis != "" {
			return &obj.Ref
		}
	}
	return nil
}

func firstFive(items []string) []string {
	if len(items) > 5 {
		return items[:5]
	}
	return items
}
