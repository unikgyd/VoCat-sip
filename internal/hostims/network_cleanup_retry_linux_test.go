//go:build linux

package hostims

import (
	"context"
	"errors"
	"testing"
)

type cleanupRetryDriver struct {
	kernelNetworkDriver
	readError, removeError error
	removes                int
}

func (d *cleanupRetryDriver) observe(op networkOperation) (string, bool, error) {
	if d.readError != nil {
		return "", false, d.readError
	}
	return d.kernelNetworkDriver.observe(op)
}
func (d *cleanupRetryDriver) remove(op networkOperation) error {
	d.removes++
	if d.removeError != nil {
		return d.removeError
	}
	return d.kernelNetworkDriver.remove(op)
}

func TestNetworkCleanupReadFailureCanRetry(t *testing.T) {
	n, s, _, _, j := securityOwnerFixture(t)
	ctx := context.Background()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	d := &cleanupRetryDriver{kernelNetworkDriver: n.driver, readError: context.DeadlineExceeded}
	n.driver = d
	if err := n.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if n.uncertain || j.record(n.bearer.selection.key).Network.Phase == "uncertain" || d.removes != 0 {
		t.Fatal("read failure permanently poisoned acknowledged cleanup")
	}
	d.readError = nil
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.bearer.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if n.bearer.pool.HasPendingClaim(n.bearer.selection) {
		t.Fatal("claim still blocks recovery")
	}
}

func TestNetworkCleanupLostRemoveACKStillBlocksRetry(t *testing.T) {
	n, s, _, _, _ := securityOwnerFixture(t)
	ctx := context.Background()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	d := &cleanupRetryDriver{kernelNetworkDriver: n.driver, removeError: context.DeadlineExceeded}
	n.driver = d
	if err := n.Close(ctx); !errors.Is(err, ErrUncertain) {
		t.Fatal(err)
	}
	d.removeError = nil
	if err := n.Close(ctx); !errors.Is(err, ErrUncertain) {
		t.Fatal(err)
	}
	if d.removes != 1 || n.record.Pending == nil {
		t.Fatal("lost ACK retried as confirmed removal")
	}
}

func TestRestartCleanupRetriesLegacyUncertainAcknowledgedLedger(t *testing.T) {
	ctx := context.Background()
	p, _, j, selection, d := recoveryNetworkFixture(t)
	owner, err := p.RecoveryCleanup(ctx, selection)
	if err != nil {
		t.Fatal(err)
	}
	c := owner.claim
	c.mu.Lock()
	next := c.record
	next.Network = cloneNetworkClaim(next.Network)
	next.Network.Phase = "uncertain"
	err = p.saveLocked(ctx, selection.key, c, next)
	c.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	d.values["foreign:route"] = "foreign fingerprint"
	recovery, err := reopenPendingNetworkWith(ctx, owner, func(*BearerLease, int) (kernelNetworkDriver, error) { return d, nil })
	if err != nil {
		t.Fatal(err)
	}
	owner.networkRecovery = recovery
	if err := owner.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.values) != 1 || d.values["foreign:route"] != "foreign fingerprint" || p.HasPendingClaim(selection) || j.record(selection.key).Token != "" {
		t.Fatal("legacy cleanup failed to release only its original acknowledged resources")
	}
}
