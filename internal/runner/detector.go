package runner

import (
	"context"
	"sync"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/adapter"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/recovery"
)

type SnapshotProvider interface {
	Snapshot(ctx context.Context) (SessionSnapshot, error)
}

type ClientSnapshotProvider struct {
	Client   *herdr.Client
	Sessions []string
}

func (p ClientSnapshotProvider) Snapshot(ctx context.Context) (SessionSnapshot, error) {
	var snapshot SessionSnapshot
	if err := p.Client.Call(ctx, herdr.MethodSessionSnapshot, herdr.NewSessionSnapshotParams(p.Sessions), &snapshot); err != nil {
		return SessionSnapshot{}, err
	}
	return snapshot, nil
}

type snapshotDetector struct {
	provider SnapshotProvider

	mu        sync.Mutex
	snapshots map[string]recovery.TargetSnapshot
}

func newSnapshotDetector(provider SnapshotProvider) *snapshotDetector {
	return &snapshotDetector{provider: provider, snapshots: map[string]recovery.TargetSnapshot{}}
}

func (d *snapshotDetector) Refresh(snapshot SessionSnapshot) {
	next := make(map[string]recovery.TargetSnapshot)
	for _, session := range snapshot.Sessions {
		for _, agent := range session.Agents {
			identity := identityFor(session.Name, agent.ID, agent.PaneID)
			ts := snapshotForAgent(session.Name, agent)
			next[identity.TargetID] = ts
		}
	}
	d.mu.Lock()
	d.snapshots = next
	d.mu.Unlock()
}

func (d *snapshotDetector) Snapshot(ctx context.Context, target recovery.TargetIdentity) (recovery.TargetSnapshot, error) {
	snapshot, ok := d.get(target.TargetID)
	if ok {
		return snapshot, nil
	}
	if d.provider != nil {
		fresh, err := d.provider.Snapshot(ctx)
		if err != nil {
			return recovery.TargetSnapshot{}, err
		}
		d.Refresh(fresh)
		if snapshot, ok = d.get(target.TargetID); ok {
			return snapshot, nil
		}
	}
	return recovery.TargetSnapshot{Identity: target, Status: recovery.TargetStatusUnknown}, nil
}

func (d *snapshotDetector) Status(ctx context.Context, target recovery.TargetIdentity) (recovery.TargetStatusSnapshot, error) {
	if d.provider != nil {
		fresh, err := d.provider.Snapshot(ctx)
		if err != nil {
			return recovery.TargetStatusSnapshot{}, err
		}
		d.Refresh(fresh)
	}
	snapshot, ok := d.get(target.TargetID)
	if !ok {
		return recovery.TargetStatusSnapshot{Identity: target, Status: recovery.TargetStatusUnknown}, nil
	}
	return recovery.TargetStatusSnapshot{Identity: snapshot.Identity, Status: snapshot.Status}, nil
}

func (d *snapshotDetector) get(targetID string) (recovery.TargetSnapshot, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snapshot, ok := d.snapshots[targetID]
	return snapshot, ok
}

func (d *snapshotDetector) upsertAgent(sessionID string, agent SnapshotAgent) {
	snapshot := snapshotForAgent(sessionID, agent)
	d.mu.Lock()
	d.snapshots[snapshot.Identity.TargetID] = snapshot
	d.mu.Unlock()
}

func (d *snapshotDetector) updatePaneAddress(targetID, paneID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snapshot, ok := d.snapshots[targetID]
	if !ok {
		return
	}
	snapshot.Identity.PaneID = paneID
	d.snapshots[targetID] = snapshot
}

func snapshotForAgent(sessionID string, agent SnapshotAgent) recovery.TargetSnapshot {
	identity := identityFor(sessionID, agent.ID, agent.PaneID)
	status := recovery.TargetStatusUnknown
	parked := false
	var evidence recovery.RecoveryEvidence
	if ad, ok := adapter.Lookup(agent.Agent); ok && agent.DetectionText != "" {
		if classification, matched := ad.Classify(agent.DetectionText); matched && classification.Matched {
			evidence = recovery.RecoveryEvidence{Adapter: ad.Name(), Agent: agent.Agent, FailureKind: string(classification.Kind), Classification: adapter.FinalLine(agent.DetectionText)}
			if ad.IsParked(agent.DetectionText) {
				status = recovery.TargetStatusParked
				parked = true
			}
		}
	}
	if agent.Status == herdr.AgentStatusWorking {
		status = recovery.TargetStatusWorking
		parked = false
	}
	return recovery.TargetSnapshot{Identity: identity, Evidence: evidence, Status: status, Parked: parked}
}

var _ recovery.Detector = (*snapshotDetector)(nil)
