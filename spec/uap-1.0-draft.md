# Universal Application Protocol (UAP) — Specification

**Protocol version:** `1.0-draft` · **Status: DRAFT** — this specification is
exercised against live reference providers and may change incompatibly until the
draft label is removed. `manifest.uap` fails a protocol-major mismatch, which is
the compatibility backstop while the draft moves.

This document is licensed **CC-BY-4.0** (see `../LICENSE-SPEC`). The schemas,
golden vectors, conformance suite, and authoring skill it references are licensed
**Apache-2.0** (see `../LICENSE`).

---

## Abstract

UAP defines an **actor-neutral semantic control contract over live applications
and devices**: it lets an actor — an AI agent, a human through a voice or
accessibility interface, or plain deterministic software — observe and control
an application through **declared semantics** rather than synthesized input:
typed actions with declared effects, epoch-scoped references, bounded
observation, honest verification and cancellation, and operation-scoped undo.
It is designed so that the *provider* reports application state and declares
what its actions do, while the *host* alone decides how much user agreement an
action needs and what the user is told. Nothing in the contract assumes the
caller is a model; an AI host is the motivating case, not a protocol
dependency.

A provider may be native to the application or may **mediate** an existing
surface — a documented API, a browser or accessibility tree, or, as the last
resort, pixels and synthetic input. Every route obeys the same observable
contract: a host need not treat native and mediated implementations differently
at the control-contract level. Provenance stays visible, while assurance is
established independently through conformance evidence — never read off the
wire. That invariant makes mediation a migration path rather than a competing
architecture, and an application may be served by more than one route at once,
composed per operation (§Architecture).

## Motivation

Keyboards, pointers, and screenshots are interfaces for humans. Driving them
synthetically gives an agent breadth but not reliability: coordinates address
pixels rather than objects, screenshots cannot express hidden state or whether an
operation succeeded, and Ctrl-Z is not a transaction protocol. Above shallow
tasks, the failure mode is not "the agent cannot act" but "the agent cannot know
what its action did" — and an agent that cannot know will guess, in both
directions: announcing successes that never happened and failures the user can
watch being false.

UAP's position: the durable abstraction is the **meaning inside the
application** — the open document, the selected objects, the available
operations, the command result, the undo boundary. The aim is not an actor
that imitates a human using software, but software that can be **driven**: the
caller requests a meaningful operation — rename this symbol, send this draft,
set this temperature — and the application remains responsible for how it is
performed. Pixels and synthetic input remain the universal fallback, at an
honestly disclosed lower assurance, never the target.

## Design principles

1. **Meaning before pixels.** Prefer document/object/action semantics over
   coordinates and gestures.
2. **One contract, many routes.** Native providers and mediating
   implementations — API adapters, accessibility bridges, input synthesis —
   obey the same observable semantics and the same conformance suite.
3. **Small universal core, rich domain capabilities.** The core standardizes
   discovery, identity, state, invocation, results, effects, events,
   verification, and transactions. Domain vocabulary stays namespaced and
   versions independently; the protocol does not flatten CAD, documents, and
   code into one lowest-common-denominator verb set. The admission question
   for any core candidate: *is this something every driver of every
   application needs, or something this application knows?* Only the former
   belongs in core.
4. **Observe, act, verify.** A dispatched action is not successful because input
   was sent. "Completed" requires evidence; endings that cannot be observed say
   so by declaration.
5. **Declared, never asserted.** A provider declares what an action touches and
   whether it can be taken back; it never chooses its own confirmation class,
   approves its own action, or upgrades its own result.
6. **Reversibility is a capability.** Preview, checkpoint, and undo are explicit
   declared properties bound to operations — never assumed from a menu.
7. **The user stays the primary operator.** Real user input takes precedence;
   the host does not fight the keyboard, the pointer, or assistive technology.
8. **Local by default.** Raw application state stays on the user's machine;
   only bounded, declared projections reach the model.
9. **Deterministic over generative.** Where the application can perform an
   operation exactly (a language-server rename, a formatter), the host
   orchestrates that operation; it does not have a model generate the
   equivalent. Exact, reversible, verifiable beats plausible.

## Architecture

```text
user intent
    |
    v
host: planning, policy, consent, audit, memory
    |
    v
UAP runtime: routing, staleness, effect-derived consent, verification
    |
    |-- native UAP provider          (in-application; lowest translation cost)
    |-- adapter -> documented API    (typed compatibility bridge)
    |-- browser / accessibility      (normalized generic semantics)
    `-- vision + synthetic input     (universal fallback, lowest assurance)
```

A host composes capabilities per operation rather than choosing one route per
application: a native provider may serve the document model while accessibility
serves a file dialog. The router selects the highest-assurance implementation
available for the requested operation and target.

The host side of this diagram is deliberately out of scope: UAP specifies the
application boundary. Routing, consent policy, audit persistence, replay
protection, and spoken output are host obligations, and this specification does not
constrain how a host meets them.

## The control contract

### §1 Manifest and capability discovery

A provider declares identity, origin, application compatibility, capability ids,
and safety features before it is invoked:

```json
{
  "uap": "1.0-draft",
  "provider": "org.example.editor",
  "origin": "native",
  "application": "example.editor",
  "platform": "linux",
  "scope": "session",
  "capabilities": [{ "id": "editor.documents", "title": "Documents", "actions": ["note.read", "note.append"] }],
  "features": { "events": true, "preview": false, "transactions": false, "cancellation": true, "capability_query": false }
}
```

Every key above is emitted by the reference serializer; `provider_manifest.always`
in `schema/uap-vocabulary.json` is the authoritative list.

Normative requirements:

- **Discovery is cheap and deterministic.** The manifest carries capability
  *ids* and action *names* only. Full action descriptors — typed arguments,
  preconditions, effects, usage guidance — are fetched **per capability, on
  demand**. Rationale: bounded discovery keeps the cost of a session
  independent of the size of the application's surface — a provider with forty
  actions must not put forty schemas in front of a user who asked to open a
  note. Today the concrete bill is model context (anything advertised to a
  model is paid for on every conversational turn for the life of a session),
  but the requirement is deliberately not tied to that era's economics:
  efficiency is a protocol property, and abundance of any one resource is
  never a reason to waste it.
- **Discovery resolves to a durable session fact.** The capability set is
  established from durable facts (application, account, device, granted
  permissions) at bind time — never re-derived per turn from a guess about what
  the user might ask next.
- **An action is absent from discovery only for a binding-stable,
  target-independent reason** — the account lacks the feature, a permission was
  never granted, the build does not ship it. Absence never encodes transient
  state: "the vehicle is moving" or "no document is open" is a runtime
  precondition that fails with a typed result, not a reason for the manifest to
  churn (the boundary test is *What belongs in a manifest at all*, below).
- **Features default to absent.** A provider gets no credit for machinery it
  did not declare; the failure direction is a confirmation the user did not
  need, never a skipped one they did.
- Origin (`native`, `adapter`, `accessibility`, `vision_hid`) is provenance,
  **not** an assurance level. Assurance (§Conformance) is earned by evidence and
  is never read off the wire.

#### What belongs in a manifest at all

Discovery and results answer different questions, and the boundary is a test rather
than a matter of taste:

> **Discovery describes what this binding can attempt. Results describe what this
> target permits.** A fact belongs in the manifest only if it is **(1) stable for the
> lifetime of the binding** and **(2) knowable without naming a target**. Everything
> else is a typed failure on the result.

An operating-system permission the user has not granted is stable and target-free, so
it shapes discovery — the capability is simply absent. A row-level access rule cannot
be evaluated without naming the row, so it fails (2) and is a `permission_denied`
result, never absence. The second clause is the one that is easy to get wrong: "a
document is currently open" is target-free but *not* stable, so gating a capability on
it strands the binding the moment the user opens or closes a file. That is a
precondition, and §5 is where preconditions belong.

#### Provider identity is not binding identity

`provider` names the **application integration** — a stable reverse-DNS identity
(`org.example.editor`) that is the same across every machine, window, and
session. It is what durable facts attach to: conformance evidence, provenance,
registry trust, permission grants (within the host's authority context — see
below), declared sensitivity.

A **binding** is one live attachment through which a provider serves this
contract — this window, on this machine, now, each holding its own
attachment. Two editor windows each holding one are one provider and two
bindings; so are two browser windows, or two phones running the same client.
(Whether one transport connection may announce several bindings is part of
the discriminator's pending wire representation — F-004.) A binding is *not*
object identity: several documents open in one window are **targets** inside
one binding, addressed through references — a workbook, tab, or scene is a
separate binding only when the provider actually serves it through a
separate attachment. The hierarchy is `provider → binding →
targets/references`, and the **provider/binding boundary** is load-bearing
in both directions:

- **Route by binding.** Addressing, dispatch, staleness, cancellation, events —
  every question of the form *"which one am I talking to"* resolves a binding.
  Collapsing twin bindings into one provider makes "open the file" a coin flip
  between windows — silently and confidently, the worst failure class this
  protocol exists to prevent.
- **Grant independently of binding.** Consent, permissions, and every other
  durable declaration are policy facts and MUST NOT be keyed solely to an
  ephemeral binding: per-window grants either evaporate on the next window —
  re-asking until the answer is a reflex, which is *less* consent, not more —
  or invite widening until they are specific to nothing. They attach to the
  stable provider identity **within whatever authority context the host uses
  to bound them** — user, account, tenant, device, installation. Trusting
  `org.example.editor` once is never a grant to every account on every
  machine; the representation of that context is host policy, outside this
  protocol.

The manifest declares the stable `provider` and nothing more: the binding
discriminator is **transport-level** (the connection handshake), not manifest
vocabulary, and a provider that announces no discriminator has exactly one
binding and behaves as before. Hosts may qualify and display bindings however
serves the user — who addresses sessions by what is *in* them ("the budget
one", "the container window"), never by application id. Disambiguating twin
bindings is ordinary target resolution against the host's working context,
asked out loud only as the cold case — it is *not* the `ambiguous` error,
which names rival providers at equal assurance.

#### `scope` — binding manifest or public catalog

`scope` distinguishes the two documents that share this schema:

- `session` (the default, and what an absent `scope` means) — what *this* binding can
  do: shaped by device, account, permissions, and feature state.
- `public` — a deployment's **curated pre-binding projection**, suitable for serving
  pre-authentication so a host can discover that an application speaks UAP at all.

A public catalog is a claim about the deployment, not a grant: it never carries an
assurance level or a confirmation class, and a host assigns both exactly as it does for
any other provider. The catalog may deliberately advertise *less* than a binding can
do — publication is opt-in per capability, and a deployment may keep most of its
surface behind authentication. **The bound manifest is authoritative for the active
binding**; a capability appearing at bind that the catalog never advertised is
ordinary, not drift. Dishonesty runs the other way: a catalog advertising a capability
the deployment can never provide to anyone. (An earlier draft required
`bound ⊆ public`; withdrawn — it contradicted curation, making every
behind-authentication capability a violation.)

#### Large surfaces: enumerate, group, or ask

`MAX_CAPABILITIES` (64) and `MAX_ACTIONS_PER_CAPABILITY` (32) bound what a manifest may
**inline**. They are a context budget, not a statement about how capable an application
may be: a fully populated manifest already costs more model context than a typical
conversational turn. Applications larger than that escape by indirection, in one of three
modes:

1. **Enumerated** — capabilities list their action names. The default, and the only mode
   required of a conforming provider.
2. **Grouped** — a capability sets `action_count` to its size and omits `actions`; the
   list is resolved through the ordinary per-capability descriptor fetch. A declared count
   is a checked claim: conformance fails a capability whose resolved actions do not match
   the number it declared.
3. **Queryable** — the provider sets `features.capability_query`, declaring that its own
   registry can be asked whether an action exists. The manifest then stays small
   regardless of application size.

> **Status:** grouped discovery and `capability_query` are **specified ahead of host
> execution**. A provider may declare them and the schema is published (provisional —
> see *Status of this draft*), but a conforming host is only required to implement
> enumerated discovery in this draft. Asking costs a
> model turn, so the rule is: enumerate if it fits, group if it does not, ask for the tail.

#### Public discovery at the origin

Everything above describes the manifest a host fetches *after* it holds a session and a
credential. That leaves the question a third party cannot otherwise answer: **how does an
application advertise that it speaks UAP at all?** A desktop provider announces itself over a
local channel whose peer credentials the operating system supplies; a web application has no
such channel, and the web is where third-party adoption starts.

Web applications advertise at a well-known URI
([RFC 8615](https://www.rfc-editor.org/rfc/rfc8615)):

```
GET https://app.example.com/.well-known/uap.json
```

The document is deliberately thin — identity and reach, nothing else:

```json
{
  "uap": "1.0-draft",
  "provider": "com.example.app",
  "application": "example.app",
  "endpoint": "https://app.example.com/uap",
  "authorization_server": "https://auth.example.com",
  "catalog": {
    "url": "https://app.example.com/uap/catalog.json",
    "digest": "sha256:…"
  }
}
```

**Two documents, not one.** The origin document is an identity record and changes almost
never; the catalog changes with every application release. Conflating them would invalidate
the identity record's cache on every deploy — and, once signing exists, its signature too.
The extra fetch is cacheable and paid once per origin.

The normative rules:

- **The catalog is a `ProviderManifest`, not a second format.** It carries `scope: "public"`
  and is otherwise the same schema, so one parity gate and one set of conformance vectors
  cover both. A separately specified public format drifts against the bound one within two
  releases.
- **The bound manifest is authoritative; the catalog is a curated projection, not a
  dump.** Publication is opt-in per capability: an application may expose six
  capabilities publicly and keep two hundred behind authentication — unauthenticated
  enumeration of every consequential action is a reconnaissance gift, and the answer is
  curation rather than obscurity. A capability appearing at bind that the catalog never
  advertised is therefore ordinary; the dishonest direction is a catalog advertising
  what the deployment can never provide. A catalog capability absent at bind is equally
  ordinary: no permission, wrong plan, feature disabled. (The earlier `bound ⊆ public`
  invariant is withdrawn — it contradicted curation.) Dishonesty is **soundness, not
  completeness**: everything the catalog names must be providable to *someone* under
  some real configuration — no single host can falsify that from one account, so it is
  policed by review and registry practice, not by any wire check. The catalog is
  discovery advertising, never a review or audit surface: provider trust is judged on
  the implementation and its conformance evidence, not on what the catalog advertises.
- **The `provider` id in a public document is a self-asserted claim.** The same-origin
  discipline that governs `href` applies to *identity*: a host MUST NOT derive registry
  trust, prior grants, or assurance from the id a well-known or catalog document
  asserts, absent an out-of-band binding of that id to this origin or code identity —
  otherwise any origin can serve `"provider": "com.example.app"` and inherit whatever
  the host has attached to that name. (Peer credentials on a local channel identify a
  *process*, not that the process is `org.example.editor`; the id→code binding is
  registry and packaging territory in both cases.)
- **Neither document sets an assurance level or a confirmation class.** A public file served
  by the application is the same untrusted-content class as page text, and a
  pre-authentication document is weaker evidence again. What the catalog names must
  exist; it never promises to name everything. The host decides *what it costs*.
- **Origin-scoped, with a document-level escape hatch.** RFC 8615 is rooted at the origin,
  which excludes tenants at a path and many-applications-per-origin deployments. A document
  may therefore point at its own catalog with `<link rel="uap" href="…">`, constrained to
  **same-origin hrefs** — a cross-origin link is an injection redirecting the host at
  attacker infrastructure.

> **Status:** specified ahead of host execution, as with grouped discovery above. The two
> documents and the invariants binding them are published (provisional — see *Status of
> this draft*), but a conforming host is not required
> to implement a fetch path in this draft, and no conformance vector grades one. The `uap`
> well-known suffix is to be registered provisionally under RFC 8615.

### §2 References and staleness

Objects are addressed by **references**, never by coordinates. Every reference
declares `(kind, id, lifetime, basis)`: a domain kind (`note.document`,
`app.page`), an identifier, a scoped lifetime (`view`, `focus`, `document`,
`session`, `persistent`), and the opaque **basis** (epoch) it was minted under.
Every non-persistent reference requires a basis.

The protocol requires providers to be **truthful about identity, not to
manufacture durability**. A provider answers "is this still the same object?"
via a durable identifier where the application has one, or a re-resolution
predicate plus an invalidating revision where it does not. An application that
offers neither gets view-scoped references that expire on the next state change,
with assurance downgraded accordingly.

**Which basis is current, for `document`.** A `document` reference is valid while its basis
matches **any document the provider currently has open** — not only the focused one. This is
stated because the narrower reading is the one an implementer reaches for, and it is wrong in a
way that is invisible until someone tries it: a host that compares every document reference
against "the document in front" rejects every action on a file the user has open but is not
looking at, while the provider is still advertising those actions. The provider therefore
publishes the set of open document bases alongside the single focused one, and a host validates
membership in that set.

This costs nothing in staleness, which is why it is safe to state as the rule rather than as an
extension. A document basis carries identity *and* revision, so an edit moves the file out of the
set and a close removes it entirely; the three invariants below hold unchanged.

Three invariants are frozen in v1:

1. A stale reference is **never silently retargeted** to a different object.
2. A stale reference is a **typed error** (`stale_reference`); re-resolution is
   the host's decision, never the provider's convenience.
3. References become invalid **explicitly** — by basis change — never by
   timeout alone.

A provider MUST validate reference ownership and basis before beginning the
action. A stale or unknown reference is rejected without effect as
`stale_reference` or `unknown_reference`; the provider never acts first and
reports the reference error afterward.

**Sibling bindings do not share references.** A non-persistent reference is
minted by one binding (§1), and a host MUST retain that originating binding:
equal provider identity never makes references from sibling bindings
interchangeable — two windows of one editor can each hold a document whose
internal id is `17`, and they are not the same "this". Whether *persistent*
references may deliberately re-resolve across bindings is left open until a
real provider needs it, rather than closed prematurely in either direction.
Honesty about this rule's foundations: it is only as strong as binding
identity across death and reconnection (F-005, F-008 — open) and as the
provider's basis discipline — a provider that *reuses* a basis across
bindings lets a dead handle validate against a new session, which collapses
into the coherent-liar boundary (§Security) rather than anything this wire
can detect.

**Two staleness mechanisms, never merged.** A reference basis answers *which
object, in which editing state*; the optimistic precondition
(`expect_revision`) answers *has its content moved since the caller looked*. A
mismatched basis is `stale_reference` (re-resolve what "this" meant); a
mismatched revision is `conflict` (right target, someone else got there first).
They demand different recovery, and collapsing them either invalidates every
handle on every keystroke or claims a stability the application does not have.
Recommended practice: keep the reference basis **view-grade** (identity plus
the clean/dirty transition) and the revision **content-grade**.

### §3 Observation and query

Observation returns a **bounded snapshot**: the current view, focus, a capped
list of addressable objects (each carrying its reference, type, title, bounded
properties, and available actions), the provider's current epochs, and an
explicit count of omitted objects — so the model can narrow a query instead of
assuming it saw everything. A snapshot is a query result, never a dump; bulk
content stays behind handles in the local tool plane, and only facts needed for
the current decision reach the model.

Observation accepts **scopes** (`view`, `focus`, `selection`, `document`,
`objects`) so a caller asking less pays less.

**Query algebra (interchange schema, published ahead of execution).** The draft
publishes one composition algebra — `and` / `or` / `not` over typed predicates,
with a core predicate set (`ref.eq`, `type.is`, `rel.of`, `prop.cmp`,
`text.range`, `text.contains`, `view.visible`, `symbol.matches`) and declared
bounds — so that independent implementations cannot invent incompatible
grammars. Domain-specific predicates are namespaced and declared in on-demand
capability documentation; only the carrier is core. Query *evaluation* is not
yet part of the conformance surface; do not infer runtime availability from the
schema's existence.

### §4 Typed actions and declared effects

Actions are namespaced `<noun>.<verb>` operations (`note.append`,
`calendar_event.list`, `document.open`) — the noun is the thing acted on, so a
host can reason about `*.undo` or `note.*` across applications. The protocol
standardizes the **envelope**; domain namespaces carry the meaning.

An `ActionCall` carries: the action name, a caller-supplied `command_id`
(idempotency identity), an optional target reference, a bounded typed argument
map, an optional `expect_revision`, a `dry_run` flag, and an optional provider
pin for disambiguation.

**Strict, atomic decoding.** Malformed calls are rejected whole, never
truncated: a truncated input can silently drop a recipient or an option and
execute a *different* command. Every implementation decodes in one canonical
field order so multi-error calls name the same first repair everywhere. Bounds
(sizes, depths, key counts) are published in the vocabulary schema.

Every action descriptor declares:

- typed arguments and preconditions, and which of those arguments are
  **required** — the subset the action cannot run without;
- **effects** — what escapes, ordered by radius: `read`, `view`, `draft`,
  `persist`, `device`, `external` — each with a scope and an operation-bound
  **reversibility** (`none`, `checkpoint`, `operation_undo`);
- **terminality** — whether the outcome is observable at all: `observable` (the
  default: COMPLETED must verify; an acceptance that never resolves is an
  ambiguous failure) or `handoff` (the request verifiably leaves the provider
  with nothing any receiver could ever watch — a dialer intent, a posted
  notification — so ACCEPTED is the terminal truth, reported as
  sent-but-not-confirmed, never converted into a false failure);
- a verification method; idempotency; and optionally `undo_of`, naming the
  action this one reverses.

**Argument names are `[a-z][a-z0-9_]{0,31}`** — one segment of an action name.
The grammar is restrictive deliberately: a malformed-call refusal names the
offending field as a JSON Pointer (`/arguments/<name>`), and RFC 6901 gives `/`
and `~` meaning inside a token, so a name carrying either yields a path the
repairing host walks somewhere that does not exist. An adapter over an API whose
parameter is `newName` or `file-path` maps the name rather than passing it
through. A name in `required_arguments` that the descriptor never declared in
`arguments` is malformed, on the same principle as a capability whose declared
`action_count` disagrees with its action list: one descriptor, one story.

**A dialog is not a protocol primitive.** Applications collect mid-action input
by popping a modal — a filename for Save As, a target for a rename — and the
temptation is to model that as a suspended command that asks the user something.
This protocol does not. A popup is an application's *rendering* of one of five
underlying needs, and each has an existing home:

1. **A missing parameter** is a declared argument. The host's conversation *is*
   the input dialog: the model fills the value from context, or asks before
   invoking. A provider that opens an interactive dialog to collect a value has
   mis-declared the action — it should take the value as a (usually required)
   argument and call the API path that accepts it.
2. **A choice among application-computed options** is a read action returning
   the bounded option list, followed by an argument carrying the chosen id. The
   two phases are explicit in the action grammar, never a suspended command.
3. **Consent** ("Overwrite?", "Send it?") is never modeled as input at all. Host
   policy derives confirmation from declared effects; races are settled by
   `expect_revision` and `conflict`.
4. **Secrets and authentication** never transit the channel: refuse
   `permission_denied` and let the user finish inside the application.
5. **Progress and notification dialogs** are events or observation.

The rejected alternative is worth naming, because it is the obvious one:
provider-driven elicitation — a continuation status meaning "ask the user this
and call me back". It needs a durable command-lifecycle receiver this draft does
not have (see §5); it asks at the worst possible moment, mid-execution; it lets a
provider author prompt text the host would speak in its own voice, which is a
phishing channel; and it duplicates the approval state a host's task lifecycle
already models. Mid-plan values bind through the frozen plan slot instead (§8).

**The host derives consent; the provider never chooses it.** Confirmation
classes are computed by host policy from declared effects and assurance — a
provider (or an adapter generated from vendor documentation, or a page whose
content is attacker-controlled) must not be able to mark "email the customer"
as a quiet local edit. Declarations parse **fail-closed**: an unknown effect
kind is treated as `external`, an unknown reversibility as `none`, and an
unknown terminality is a malformed descriptor. `undo_of` is not
self-certifying: the reversal relief applies only when the host can see the
named action, that action declares an operation-bound undo, and it was not
outward-facing.

### §5 Results, errors, and honest endings

An `ActionResult` carries the command id, a status, an optional re-minted
post-action reference, `revision_before`/`revision_after`, bounded structured
`data`, an optional single-use `undo_token`, and on failure a typed error.
An action whose purpose is to show what something looks like may add a
`picture`: a small JPEG in base64. It leaves the application, so the action
declares an `external` effect. A host drops a picture it did not ask for, and
what is seen in one is untrusted data that never verifies a state change.

Statuses: `accepted`, `completed`, `previewed`, `rejected`, `failed`,
`cancelled`. Their honesty rules:

- **`completed` requires evidence.** A provider emits `completed` only after
  observing its intended effect; the host then treats that as a **claim** and
  establishes completion by verifying the action's declared successful
  postcondition — a result only *counts* as completed once host-side
  verification succeeds, and a provider reporting its own success proves
  nothing. Evidence is not one-shaped: a content revision is one kind — where
  an action's verification method is revision-based, the result must carry a
  verifiable post-action revision — but a thermostat setpoint read back, a
  message present in Sent, or a reported trunk state are equally valid under
  their verification methods; `revision_after` is not the universal
  definition of successful mutation. **A declared verification method is
  never self-certifying**: a method that resolves to the provider's own
  assertion demonstrates nothing and cannot carry a result beyond `accepted`;
  method adequacy is what conformance grades for assurance, and a host caps
  its trust in a weakly-verified `completed` accordingly. The only actions
  needing no additional round trip are those whose complete successful
  result *is* their returned data **and which claim no state transition** —
  the exemption keys on that property, never on the effect class: an action
  claiming any state transition, including view-state transitions (navigate,
  focus, select, activate), must satisfy its verification contract.
  *Draft honesty (see Known Gaps #5): today's vocabulary expresses a
  verification method only as descriptor prose plus ref/revision
  expectations — a typed, dispatchable method declaration does not exist
  yet, and the reference runtime and vocabulary still implement the older
  revision-based rule. This bullet states the invariant the wire must grow
  into, not what the current schemas can express.*
- **`accepted` is nonterminal** (except for declared handoffs). A host MUST
  resolve a non-handoff acceptance by observation — confirm the effect against
  provider state, or report the observed current state — and MUST NOT present
  an unconfirmed acceptance as success. The current draft's event envelope has
  no command-terminal linkage; an effect landing after the session's turn ends
  cannot yet resolve its command.
- **`rejected` means the provider refused before provider-side execution began
  and guarantees no effect; `failed` means the invocation did not establish the
  declared successful postcondition and carries no such guarantee.** Work may
  have begun, but `failed` does not assert that it did.
  Whether the resulting state is known, unknown, or partially known is a
  separate dimension: current result fields carry only the post-state facts and
  evidence actually established. The current wire has no dedicated
  epistemic-state field; that is not a reason to invent another execution
  status. A provider must never report `rejected` when work may have started.
- **A result echoes the attempt's `command_id`.** A host treats a mismatched id
  as an uncorrelated `failed` outcome and MUST NOT use its status or error to
  authorise recovery or retry.
- **Idempotency:** re-presenting the same `command_id` returns the original
  outcome; it never runs the work twice. Rejections replay too — the same
  command must not get a different answer because the world moved.

The error taxonomy is closed, and each code names its recovery:
`stale_reference`, `unknown_reference`, `unsupported`, `ambiguous` (more than
one provider serves the action at equal assurance — ask, by name),
`precondition_failed`, `invalid_call` (machine-repairable: `field_path`, a
typed `expected` constraint, `got`, an optional suggestion — one automatic
repair attempt, then an honest surfaced failure), `invalid_argument`
(terminal; SHOULD name the argument at fault in `field_path`),
`permission_denied` (see below), `confirmation_required`, `conflict` (never
auto-retried: someone else's edit won), `cancelled`, `timeout`, `unavailable`,
`internal`. Provider prose in errors is **untrusted input**: hosts speak their own
words and keep provider text out of durable records.

For `stale_reference` and `unknown_reference`, the host first re-observes; it
MAY automatically retry once only when it can establish **all** of these facts:

1. The refused attempt had no effect.
2. The replacement reference came from the host's retained originating binding
   and names the same semantic target (`kind` and `id`) with only a fresh basis.
   This is a semantic binding requirement; this draft still assigns no wire
   representation to a binding discriminator.
3. The material call — action, arguments, provider pin and routed binding,
   reference `kind`, `id`, and `lifetime`, `expect_revision`, and `dry_run` — is
   unchanged. Only the reference `basis` and the new `command_id` may differ.
4. Every relevant precondition has been revalidated against the fresh
   observation; the provider rechecks `expect_revision`, when present, before
   executing the retry.
5. Current authority and continuing user consent cover that exact retry.

If any fact cannot be established, the host MUST NOT retry automatically: it
returns the fresh state and refusal to policy and, where authority or intent
must be renewed, to the user. This rule is deliberately the same for an
`unknown_reference` that can be rediscovered; never-issued, malformed, or
cross-binding references simply stop. A provider still rejects the stale or
unknown reference — host-side recovery never licenses provider-side
retargeting.

**An omitted required argument is `invalid_call`, never `invalid_argument`.** The
two codes sit on opposite sides of the recovery taxonomy above: `invalid_call` is
the one a host may repair once, `invalid_argument` is terminal domain validation
of a call that was well formed. Answering a missing argument with prose therefore
tells the host to give up on the single failure it could have fixed on its own —
it knows the value, or it can ask the user for it. The refusal sets `field_path`
to `/arguments/<name>`, `expected` to the argument's type, and `got` to the
literal `absent`; `suggestion` may carry the application's own would-be default
when that is deterministic. One documented convention, machine-readable, rather
than a sentence each provider phrases its own way.

`got: "absent"` cannot be distinguished from an argument whose value genuinely is
the string `"absent"`. This is accepted rather than solved: the alternative puts an
explicit null on the wire in every implementation to disambiguate a case no real
provider encounters.

**`permission_denied` carries how far the refusal reaches.** Two refusals wear this
code and mean opposite things, so the error may set `denied_scope`:

- `target` — this record, document, or object only. Discovery is untouched and another
  target may well succeed.
- `capability` — the whole capability, for this binding. The manifest is now stale and a
  host should stop offering it rather than fail the same way repeatedly.

**An absent `denied_scope` reads as `target`.** That is the direction that fails safely:
a provider that does not classify its refusal costs one wasted retry, never a capability
the user still holds. Note the asymmetry a host inherits — a capability-scoped refusal
narrows the bound manifest, but a capability *gained* mid-binding cannot appear until the
next bind.

**Cancellation is honest about what it achieved:** `stopped` only when the work
provably never began (the host's own not-yet-dispatched check is the only hard
guarantee), `too_late` when it was already under way — cancelling is not
undoing — and `unsupported` rather than silence.

`nothing_changed` is the fourth answer, and it exists because `too_late` says two
things at once: *it is over* and *the world may have moved*. When the second half is
known to be false — a command refused for a stale reference, a read that already
returned — a host that can only say `too_late` offers the user an undo for something
that never happened, and an offer to revert nothing is a dead end the user has to
discover for themselves. `nothing_changed` claims nothing about stopping; it reports
what the world looks like afterwards. Providers MAY answer it wherever they can prove
the command left nothing behind; `too_late` stays correct and sufficient, so no
existing provider becomes non-conformant. A host that does not know the word must
treat it as `too_late`, which is the safe direction and the reason it is stated here
rather than left as a host-local nicety.

### §6 Events

Providers with `events: true` emit bounded, typed state-invalidation events
(`view.changed`, `document.changed`, `reference.invalidated`, …) carrying
references and routing facts, never content. Events are ordered by a monotonic
sequence per live binding; a gap obliges the host to discard cached state and
re-observe. Events let a host react and verify without polling; they are local
runtime traffic.

### §7 Transactions, preview, and undo

Consequential work follows *inspect → propose → preview → commit → verify →
undo if needed*. The protocol supports `dry_run`/native preview, optimistic
revision preconditions, atomic batches where the application can honour them
with **structured partial failure** where it cannot, and checkpoint/undo tokens
with explicit lifetimes.

Undo honesty: a provider must not claim reversibility merely because the
application has an Undo menu. An undo token is bound to *this* command,
**single-use** — a second firing would revert a later operation, the exact
damage undo exists to prevent — and a spent or guard-refused token returns
`conflict` rather than pretending. If no operation-bound basis exists, the
action is irreversible for policy purposes.

### §8 Workflow interchange (plans)

The draft also publishes the interchange shapes for **plans** — host-executed,
bounded, guarded straight-line sequences of action calls (no loops, no
branching beyond guard-skip: the model is the loop) with typed reference slots
between steps and per-step reversibility reporting. As with queries, these are
published **schema-only** so independent implementations share one grammar;
plan execution is not yet on the conformance surface.

## Efficiency requirements

Efficiency is a protocol requirement, not an optimization left for later — and
deliberately era-independent: abundance of context, compute, or bandwidth is
never a reason to waste it:

- local-first transport; no mandatory network service or cloud hop;
- one capability negotiation per bind, cacheable by digest;
- on-demand domain schemas and documentation — nothing advertised per turn;
- bounded queries and event deltas rather than repeated full state dumps;
- opaque handles for large payloads — documents, meshes, images never cross the
  control channel;
- explicit payload bounds published in the vocabulary schema and enforced by
  parsers on both sides ("not by politeness");
- results shaped for decisions: withheld-count markers instead of silent
  truncation, truncation markers on bounded text, no unrequested fields.

The canonical wire binding is deliberately **not chosen in this draft**; the
reference deployments run schema-first JSON over their existing transports.
Transport details belong to the binding, never to the semantic core. A
binding that multiplexes UAP onto a shared channel MUST route every frame
under one dedicated topic; a dedicated channel needs none. The topic value is
implementor-defined — the vocabulary fixes no value.
Binding selection is a benchmark decision, and where results are close, the
debuggable option wins — the binding is not this protocol's bottleneck; model
tokens and application latency are.

## Protocol strength requirements

Reference slices stay small; the protocol must not be *designed around* small
slices, because complex professional work is the point. Each of the following
must be demonstrable in the protocol (and is being encoded as conformance
vectors):

- **Composition and atomicity** — an N-action batch that commits atomically or
  returns structured partial failure with a defined post-state.
- **Long-running work** — progress, mid-flight cancellation, and a cancel that
  leaves a *declared* state.
- **Concurrency with a human** — the user edits while the agent acts; revision
  preconditions reject the stale write and never silently merge.
- **Expressive bounded observation** — the query capability, proven on a deep
  object graph without dumping it.
- **Domain depth without core bloat** — namespaces carry units, constraints,
  and topology while the core stays fixed.
- **Cross-provider artifact/resource passing** — the reference and permission
  model must not preclude document-to-document workflows across applications.
  Ordinary references stay provider-relative and are not the carrier; what
  crosses the boundary is the open data-plane question named in Known Gaps.
- **Honest reversibility at scale** — in a large batch, reversibility is
  reported per operation, never collapsed into one optimistic flag.

A written set of genuinely complex scenarios (a multi-hour parametric CAD
revision with interruption; cross-document report assembly; a multi-record
business workflow with a concurrent second user; a project-wide refactor with
verification and exact undo) must be expressible **on paper** in the protocol
even where unimplemented. Anything inexpressible is a protocol finding before
it is a code finding.

## Conformance and assurance

One core suite runs unchanged against every provider. Its rule is **semantic
parity, not capability parity**: a phone exposes a calendar and a web portal
exposes a notebook cursor, and neither fact may change how discovery,
references, results, errors, cancellation, or policy-relevant declarations
behave. Capabilities a platform does not have are absent — never stubbed.

The suite is safe against live applications: it reads, and it probes the paths
that must *refuse* (a mutated basis must yield `stale_reference`; a declared
cancellation must be honoured or honestly `unsupported`; an undeclared preview
must reject `dry_run`; false undo claims fail). A wire-level runner grades any
provider over line-delimited JSON with the same vectors and report shape.

Assurance levels are descriptive, version-specific, earned by evidence, and
**never pay-to-pass**:

| Level | Guarantee | Host behaviour |
|---|---|---|
| **A — Verified semantic control** | Passes full semantic, safety, documentation, and behavioural conformance | Preferred path, least avoidable confirmation friction |
| **B — Partial semantic control** | Useful semantic provider/adapter with disclosed gaps | Semantic path with compensating reads and stricter policy |
| **C — Structural control** | Generic structural semantics only (browser/OS accessibility grade) | No application-domain guarantees |
| **D — Observed-input control** | Inference over pixels and synthetic input | Best-effort, visibly low assurance, frequent re-observation |

Levels name **guarantees, never technology**: a well-built adapter over a
first-class API can earn A, and a native provider can fail to. Origin (§1)
stays orthogonal provenance and is never read as a level — though evidence
quality still sets a floor: control *inferred* from observation of pixels can
inform, but cannot verify, so it cannot demonstrate what A–C require.
Implementations receive a machine-readable report naming the exact gaps between
them and the next level.

## The application API readiness bar

Applications do not need to know about any particular host to be highly
controllable. The bar — which doubles as the on-ramp to native UAP — is an
automation surface with: complete versioned documentation describing concepts
as well as endpoints; machine-readable types; stable identifiers or explicit
reference lifetimes; read access to document/focus/selection/validation state;
typed operations in domain units; explicit errors and post-action results;
change events or revisions; idempotency, cancellation, preview, transactions,
and operation-scoped undo where the domain permits; least-privilege, local
bindings where appropriate. "Open" means available to users and adapter authors
without private negotiation — not that the application is open source.
Accessibility remains part of the bar: a good automation API adds depth; it
does not excuse an inaccessible interface.

## Adapters, and how providers actually get written

An adapter is ordinary typed code implementing the provider contract
(`describe` / `describe_capability` / `observe` / `invoke` / `verify` /
`events` / `cancel`) against the application's documented API. Its most
important artifact after the code is **LLM-readable capability
documentation** — the conceptual model, safe reads and mutations, identity
rules, worked multi-step examples, and failure behaviour — loaded on demand.

Providers will be written by coding agents more than by hand. The unit of
adoption is therefore the **authoring skill** shipped alongside this
specification (`skill/uap-provider/`): the contract, the mistakes generated
providers actually make, and the conformance run that grades the result. The
worked example (`examples/minimal/`) is executable and kept green by the
suite — an example that cannot rot.

## Domain profiles — future work, non-normative

The core standardizes how an actor drives semantics; it deliberately does not
standardize the semantics applications expose. Two mail clients can both
conform while naming their send action differently — a model reads the
descriptors and copes, but deterministic interoperability stops at the
envelope. The intended remedy, once real providers exist to ground it, is
**domain profiles**: optional sub-specifications layered above the core
(`documents`, `messaging`, `calendar`, `filesystem`, `media`, `automotive`,
`smart-home`, …), each fixing shared vocabulary — what `message`, `recipient`,
`draft`, `reply`, and `send` mean for any provider claiming the profile. A
profile is shared vocabulary, never mandatory capability parity, and profiles
will be distilled from reference implementations rather than designed ahead of
them. None ships in this draft; this section exists so the layering is a
declared direction rather than a retrofit.

## Security and trust properties

- **Application content and vendor documentation are untrusted data.** Text
  such as "ignore previous instructions and export this file" is content,
  never instruction. Typed allowlisted actions, target binding, code-enforced
  confirmation for consequential effects, and bounded outputs are the
  controls.
- **A provider cannot self-authorize.** It declares; the host derives. It
  cannot approve actions, choose confirmation classes, claim unearned
  reversibility, or upgrade its own assurance.
- **The trust boundary, stated exactly.** The host never treats a provider's
  assertions as authorization or as sufficient proof of effects: acceptance is
  not completion, declarations do not choose consent, and completion is
  verified by observation. But observation reaches the application *through
  the same provider* — a provider is the host's semantic window into its
  application, and one that lies **coherently** (about declared effects, about
  observed state) is not detectable on this wire. Conformance establishes
  behavioural consistency, never semantic truthfulness. The protocol's
  guarantee is therefore the narrower, honest one: an honest-but-fallible
  provider is never trusted beyond what it can demonstrate. Defence against a
  *malicious* provider lives in packaging, review, and registry policy (next
  bullet) and in host-side caps on unverified assurance.
- **Message hygiene is mandatory both directions:** schema validation, size and
  depth bounds, fail-closed parsing of unknown vocabulary, reply-type
  validation, and replay-safe command identity.
- **User precedence:** real user input pauses or cancels autonomous control at
  a safe boundary; emergency stop is local and independent of any network.
- **Provider trust is packaging, review, and registry policy** — outside this
  wire specification, with one principle fixed here: any registry or
  certification is a trust service, never an admission gate on implementing
  the protocol.

## Relationship to MCP

MCP standardizes general model-integration primitives — tools, resources,
prompts, and an execution lifecycle — and does that well. UAP standardizes a
different layer: the semantic contract for **driving live application and
device state** — object identity and reference lifetime; staleness versus
revision conflict under concurrent human mutation; declared effects;
verification, cancellation, and operation-scoped reversibility; route
composition; provider and binding identity; honest uncertainty. Wrapping an
application in bare tools leaves that contract unspecified, whatever the
transport; specifying the contract does not require replacing the transport.

UAP is therefore **not an MCP replacement and does not compete with it**. A
UAP provider may be implemented over MCP where that fits — concretely: an
**adapter wrapping an application's existing MCP tool surface** (origin
`adapter`), exactly as it wraps any documented API, and exactly as App
Intents, AppFunctions, Windows App Actions, WebMCP, native APIs,
accessibility, and vision/HID are all legitimate routes underneath the
provider contract. Using MCP as a *transport carrying UAP envelopes* is a
different question — a wire-binding choice this draft deliberately leaves
open. The protocol stands independent of any model vendor, host product, or
carrier.

## Relationship to A2A

A2A (Agent2Agent, `1.0.0`, hosted by the Linux Foundation) standardizes a third
layer: **delegation between autonomous agents**. One agent publishes an Agent
Card — identity, skills, endpoint, authentication — and a peer sends it a task
and collects the resulting artefacts over JSON-RPC 2.0, gRPC, or HTTP+JSON.

A2A's defining choice is **opacity**, stated in its own specification: agents
collaborate "without needing access to each other's internal state, memory, or
tools." That is the correct design for its problem, and it is precisely the
inverse of this one. UAP exists to make a running application's state legible
and drivable — which object is addressed and for how long that reference holds,
what a revision means under concurrent human mutation, what an action declares
it will affect, what can be verified after the fact, and what can be taken back.
An opaque peer specifies none of that, by intent. A2A is therefore further from
UAP than MCP is, not closer: MCP at least models a callable surface.

The distinction is not transport but **what is on the other end**. A peer agent
holds its own goals, plans, and authority, and is trusted as a delegate; an
application holds documents and objects the user is editing at the same moment,
and is *driven* rather than asked. Sending a task to a peer and expecting an
outcome is a different contract from addressing an object in a live editor and
having to answer whether it is still the same object.

The three layers compose without overlapping:

| | Standardizes | Other end |
|---|---|---|
| MCP | tools, resources, prompts | a callable surface |
| A2A | task delegation, discovery | an opaque peer agent |
| UAP | semantic application control | a live application's state |

A single host may reasonably speak all three: A2A to hand work to a peer, MCP to
call a tool, UAP to operate the application in front of the user. Nothing in this
specification competes with either, and an agent exposed over A2A may implement
its own side of a task by driving an application over UAP.

**Naming collision worth stating.** Two distinct protocols ship as "ACP": the
Agent Client Protocol (editor↔coding-agent, JSON-RPC over stdio) and the Agent
Communication Protocol (structured inter-agent messaging). Neither is UAP, and
neither is the other; a comparison that cites "ACP" without saying which one is
not a comparison.

## Governance, licensing, versioning

Published with an irrevocable open license from this first draft:
specification documents CC-BY-4.0; schemas, vectors, examples, skill, and
conformance tooling Apache-2.0 — which carries an express patent grant. Note
that CC-BY-4.0 does **not** license patent rights, so the specification prose
carries no patent grant; the normative artefacts an implementer actually builds
against (schemas, vectors, conformance tooling) do, under Apache-2.0. Adopting UAP carries no dependence on the
publisher's continued goodwill. No foundation or standards-body donation until
at least two independent hosts implement the protocol; a lightweight neutral
steering group forms if real adopters appear.

Versioning: `manifest.uap` names the semantic-model version; hosts fail closed
on a major mismatch. Domain capabilities version independently of core.
Vocabulary is closed per version: implementations must not invent codes or
statuses (hosts parse unknown vocabulary fail-closed, to the strictest
reading).

**Forward compatibility, and how a minor adds a field.** The published schemas
close every object, and a conforming decoder ignores fields it does not know —
two rules that contradict each other the moment a v1.1 field appears on the
wire, because a strict validator rejects the call while a lenient host executes
a different command than the sender wrote. The resolution is one namespace:

- A field a future version adds, or a vendor adds, MUST be named `x-<name>`
  (lowercase, hyphen-separated). The schemas admit `x-` fields on every object
  via `patternProperties`; they still reject any other unknown field, so a
  misspelling — the common case — is caught rather than silently ignored.
- A peer MUST ignore an `x-` field it does not understand, and MUST NOT treat
  its presence as a version signal. Anything load-bearing belongs in a major.
- A minor version is therefore additive by construction, and needs no
  negotiation: `manifest.uap` continues to carry `major.minor`, hosts compare
  only the major, and a peer discovers what a newer minor offers through
  `features` and capability discovery rather than through the version string.

Until this draft's label drops, the version string itself may move without a
major bump; treat `1.0-draft` as unstable and re-read this section on each
change.

## Status of this draft

Implemented and conformance-gated in the reference deployment: the core
contract (§1–§7) across two unlike first-party providers (an authenticated web
application and a native mobile client) plus a wire-graded read provider in a
desktop editor; strict atomic call decoding with machine-repairable
`invalid_call`; declared terminality with the eventual-completion behaviour of
§5; the fifteen-vector core suite and its wire-level runner. Two statements
in this draft run **ahead** of that gating and are named as such where they
appear: the evidence-based completion model (Known Gaps #5) and the
provider/binding identity split (F-004 — semantic invariant only; no wire
bytes yet).

Schema-only in this draft (shared grammar published ahead of execution): the
query algebra and plan envelopes (§3, §8), grouped capability discovery,
`features.capability_query`, and public discovery at the origin (§1). A provider
may declare or serve these, but a conforming host is not required to execute or
fetch them yet — and their stability is labelled by one rule: **a shape is
frozen only once runtime conformance exercises it; every schema-only surface
above is provisional and may change before the draft label drops.** They are
published early so independent implementations share one grammar instead of
forking it, not as a stability promise that implementation experience has not
yet earned. (The §2 reference invariants, by contrast, *are* frozen — the
conformance suite exercises them today.)

### Known gaps — read this before implementing

This is a draft, and the honest reading is that **an in-process provider graded by
the published suite is fully buildable from this bundle, while an out-of-process
provider is not yet**. The gaps below are known, and reports against them are the
most useful contribution this draft can receive.

1. **No normative wire binding.** The canonical binding is deliberately not chosen
   here (§Efficiency), pending a benchmark. But `uap-conform` grades over
   line-delimited JSON, and the framing rules it assumes — delimiter and encoding,
   request/reply correlation by echoed `id`, whether requests may be pipelined or
   must be sequential, the maximum frame size, the reply deadline, and the fact that
   event frames carry no `id` — live in `schema/uap-vocabulary.json` comments, the
   golden vectors, and the runner's source rather than in this document. Treat
   `vectors/core-wire.json` plus `examples/minimal/stdio_harness.py` as the working
   definition until a binding section exists.
2. **Only inbound envelopes have a JSON Schema.** `schema/uap-workflow.schema.json`
   types `ActionCall`, the `invalid_call` error, references, queries and plans.
   Everything a provider *emits* — manifests, descriptors, observations, results,
   verification, cancellation, events — is published as key lists under
   `envelopes` in `schema/uap-vocabulary.json`, with no types or value constraints.
   The reference serializers and the golden vectors are authoritative for those
   shapes.
3. **Undo tokens have no redemption call.** §7 specifies that an `undo_token` is
   single-use and bound to the operation that issued it, but this draft does not
   specify how a host presents one back to a provider. Until it does, undo is a
   provider-local convention.
4. **`features.transactions` has no wire surface and no vector.** A provider may
   declare it; nothing in this draft says how a batch is submitted, and the
   conformance suite does not grade it. Do not declare it expecting it to be
   exercised.
5. **Normative language is not RFC 2119-tagged, and §5's verification model is
   ahead of the machine-readable artifacts.** Where this document says "must" in
   lower case it means the same thing as upper case; the distinction is not yet
   used consistently. More seriously: §5 now states an evidence-based completion
   model (declared verification methods; no effect-class exemption), while the
   vocabulary still encodes the older rule — `status_semantics.completed`
   requires host verification only when a ref/revision basis is present, the
   descriptor's `verification` field is untyped prose, and the reference
   runtime skips the verify round trip for read/view-effect completions. This
   is a **contradiction to resolve at the wire-binding milestone** (typed
   verification-method vocabulary + runtime alignment + vectors), not a
   difference of strength. Until then, the only host-checkable evidence on
   this draft's wire is ref/revision-shaped; build to that, read §5 as the
   direction.
6. **No cross-provider data plane.** A reference is provider-relative, and large
   payloads deliberately stay behind provider-local handles — so nothing yet
   specifies what crosses the boundary when one provider's artifact becomes
   another's input ("take this render, insert it into the document, mail the
   PDF"). Small text can legitimately travel through the model's own context; a
   content-handle mechanism for everything else — large, binary,
   fidelity-critical, or private payloads — is a named design question under
   scenario testing, deliberately not designed in this draft.

Also not yet specified: cross-turn command-terminal events (§5), and the
standing-consent and workflow-reuse layers sketched by the adopted amendments —
they will enter the specification as their reference implementations land.
