# Sheepdog Monitoring

Sheepdog recognizes narrowly defined resumable agent failures and drives affected Herdr panes back into the working herd without crossing human-approval boundaries.

## Language

**Resumable Failure**:
A rate limit or transient provider/network failure that an agent adapter explicitly recognizes as safe to resume automatically. Permission approvals, requests for human input, and unknown blocked conditions are excluded.
_Avoid_: Blocked state, retryable error

**Hook Worker**:
A short-lived plugin process launched by a Herdr event hook to evaluate and advance one observed pane condition.
_Avoid_: Daemon, watcher

**Reconcile Run**:
A scheduled full check of every live agent pane, including panes already waiting for a safe resume time.
_Avoid_: Poll, sweep worker

**Scheduler**:
An external platform facility that triggers Reconcile Runs but does not own pane recovery state.
_Avoid_: Monitor, daemon

**Recovery Runner**:
Any Hook Worker, Reconcile Run, or optional Daemon instance that evaluates a pane through the same recovery rules.
_Avoid_: Worker process

**Recovery Lease**:
A time-bounded, per-pane claim that permits exactly one Recovery Runner to evaluate and potentially resume that pane.
_Avoid_: Lock file, ownership

**Daemon**:
An optional long-lived Recovery Runner that subscribes to Herdr events for faster response while preserving Hook Workers and Reconcile Runs as the baseline recovery path.
_Avoid_: Required service, state owner

**Retry Policy**:
The configurable limits and timing used when a recognized Rate Limit has no known reset time. It is bounded and escalates to human attention when exhausted.
_Avoid_: Infinite retry, retry timer

**Supported Agent**:
An agent with an explicit, tested adapter whose failure evidence and resume interaction are known to Sheepdog.
_Avoid_: Detected agent, compatible agent

**Observe-Only Agent**:
An agent Herdr detects but Sheepdog cannot safely resume because no tested adapter exists. Sheepdog may capture evidence and notify, but never injects input.
_Avoid_: Unsupported failure, generic agent

**One-Shot Override**:
A user-provided resume time for one currently recognized Resumable Failure. It changes timing only and cannot authorize an unsupported agent or unknown condition.
_Avoid_: Manual retry, policy override

**Recovery Target**:
The stable Herdr terminal identity associated with an agent process, together with its current pane address. Recovery state follows proven terminal identity across pane moves; without one, Sheepdog reclassifies rather than correlating heuristically.
_Avoid_: Pane, agent session

**Confirmed Recovery**:
A resume attempt after which the same Recovery Target returns to Herdr's `working` state within the configured confirmation window.
_Avoid_: Successful injection, banner cleared

**Failure Episode**:
One continuous occurrence of the same adapter-recognized Resumable Failure on one Recovery Target, from first recognition until Confirmed Recovery, cancellation, or human acknowledgement.
_Avoid_: Error event, retry attempt

**Needs Attention**:
A terminal recovery state reached when a Failure Episode exhausts its Retry Policy and requires explicit human action.
_Avoid_: Failed pane, blocked

**Evidence Capture**:
An explicit, locally previewed and redacted recording of the bottom detection region used to develop or test an agent adapter. It remains local until a human separately approves moving it into the repository.
_Avoid_: Screen dump, telemetry
