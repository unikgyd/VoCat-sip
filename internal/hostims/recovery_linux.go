//go:build linux

package hostims

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

type recoveredNetworkCleanup struct{ network *kernelNetworkLease }
type retiredNetworkCleanup struct{}

func (retiredNetworkCleanup) Close(context.Context) error { return nil }

func (r *recoveredNetworkCleanup) Close(ctx context.Context) error {
	n := r.network
	// Both routines retain the same network gate/ledger after cancellation.
	// Never create keys, routes, reservations or a new PDN to recover cleanup.
	if err := runKernelSecurity(ctx, n, func(worker context.Context) error {
		if n.security != nil {
			return n.security.cleanup(worker)
		}
		return nil
	}, nil, nil); err != nil {
		return err
	}
	// If the old process's security record has not yet been reopened, recover
	// its original reservations before attempting any network-object removal.
	if err := recoverRemainingSecurity(ctx, n); err != nil {
		return err
	}
	return n.Close(ctx)
}

func recoverRemainingSecurity(ctx context.Context, n *kernelNetworkLease) error {
	// Snapshot only under the same gate used by late security workers.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-n.gate:
	}
	pending := n.record.Security != nil
	n.gate <- struct{}{}
	if !pending {
		return nil
	}
	return recoverKernelSecurity(ctx, n)
}

func reopenPendingNetwork(ctx context.Context, owner *PendingBearerCleanup) (interface{ Close(context.Context) error }, error) {
	recovery, err := reopenPendingNetworkWith(ctx, owner, func(lease *BearerLease, table int) (kernelNetworkDriver, error) {
		driver, err := openLinuxNetworkKernel(lease, false)
		if err == nil {
			driver.table = table
		} // Reuse the old scope; never find/create another table.
		return driver, err
	})
	if err == nil {
		return recovery, nil
	}
	if retireErr := retireDeadOwnerPendingNetwork(ctx, owner); retireErr == nil {
		return retiredNetworkCleanup{}, nil
	}
	return nil, err
}

func matchesNetdevAnchor(name, expected string) bool {
	if name == "" || expected == "" {
		return false
	}
	path, err := filepath.EvalSymlinks(filepath.Join("/sys/class/net", name))
	if err != nil {
		return false
	}
	var stat unix.Stat_t
	if unix.Stat(path, &stat) != nil {
		return false
	}
	return hashText(fmt.Sprintf("%s:%d:%d", path, stat.Dev, stat.Ino)) == expected
}

func retireDeadOwnerPendingNetwork(ctx context.Context, owner *PendingBearerCleanup) error {
	return retireDeadOwnerPendingNetworkWith(ctx, owner, securityReservationDirectory)
}

func retireDeadOwnerPendingNetworkWith(ctx context.Context, owner *PendingBearerCleanup, securityDir string) error {
	if owner == nil || owner.pool == nil || owner.claim == nil {
		return ErrSelection
	}
	c := owner.claim
	c.mu.Lock()
	r := c.record
	valid := c.adopted && c.pendingCleanup == owner && c.lock != nil && !c.busy && c.preparedAccess == nil &&
		!c.storageFailed && len(c.retained) == 0 && len(c.networkHolds) == 0 && r.Token == owner.token && r.Stage == "active" &&
		!r.Uncertain && r.Pending == "" && !r.SIMPending && !r.SIMUncertain && !r.RuntimePending && !r.RuntimeUncertain
	record := cloneNetworkClaim(r.Network)
	c.mu.Unlock()
	if !valid || !retryableNetworkCleanup(record) {
		return ErrUncertain
	}
	if owner.pool.authorize(ctx, owner.selection) != nil {
		return ErrDenied
	}
	snapshot := owner.selection.snapshot
	if r.Owner == snapshot.Owner || r.CardBinding == "" || r.CardBinding != snapshot.Binding.cardFingerprint() {
		return ErrChanged
	}
	for _, path := range snapshot.Bearers {
		if path == r.Path {
			return ErrChanged
		}
	}
	if owner.pool.conflicts(ctx, owner.selection, snapshot, r.Options, "") != nil {
		return ErrConflict
	}
	currentNS, err := namespaceIdentity("/proc/self/ns/net")
	if err != nil {
		return err
	}
	if currentNS == record.Namespace {
		namespace, err := os.Open("/proc/self/ns/net")
		if err != nil {
			return ErrNetwork
		}
		handle, err := netlink.NewHandleAt(netnsHandle(namespace), unix.NETLINK_ROUTE)
		if err != nil {
			_ = namespace.Close()
			return ErrNetwork
		}
		k := &linuxNetworkKernel{handle: handle, namespace: namespace, name: record.Interface, index: record.Index, table: record.Table}
		defer k.close()
		if handle.SetSocketTimeout(2*time.Second) != nil {
			return ErrNetwork
		}
		ruleSocket, err := nl.GetNetlinkSocketAt(netnsHandle(namespace), netns.None(), unix.NETLINK_ROUTE)
		if err != nil {
			return ErrNetwork
		}
		k.ruleSocket = &nl.SocketHandle{Socket: ruleSocket}
		timeout := unix.NsecToTimeval((2 * time.Second).Nanoseconds())
		if ruleSocket.SetSendTimeout(&timeout) != nil || ruleSocket.SetReceiveTimeout(&timeout) != nil {
			return ErrNetwork
		}
		cookie, err := unix.GetsockoptUint64(ruleSocket.GetFd(), unix.SOL_SOCKET, unix.SO_NETNS_COOKIE)
		if err != nil || cookie == 0 {
			return ErrNetwork
		}
		k.namespaceCookie = cookie
		k.anchorKey = record.Anchor

		alive := false
		if link, err := handle.LinkByIndex(record.Index); err == nil {
			if link.Attrs().Name == record.Interface && matchesNetdevAnchor(link.Attrs().Name, record.Anchor) {
				attrs := link.Attrs()
				if attrs.MasterIndex != 0 || attrs.MTU < 68 {
					return ErrNetworkConflict
				}
				k.parent, k.mtu, k.mac, k.kind = attrs.ParentIndex, attrs.MTU, attrs.HardwareAddr.String(), link.Type()
				k.up = attrs.Flags&net.FlagUp != 0
				alive = true
			} else if matchesNetdevAnchor(link.Attrs().Name, record.Anchor) {
				return ErrChanged
			}
		} else if link, err := handle.LinkByName(record.Interface); err == nil && matchesNetdevAnchor(link.Attrs().Name, record.Anchor) {
			return ErrChanged
		}
		if sec := record.Security; sec != nil {
			if !validSecurityClaim(sec) || sec.Pending != nil || sec.Phase == "uncertain" {
				return ErrUncertain
			}
			reservations, err := openSecurityReservations(securityDir, record.Namespace, sec.Token, sec.Mark, sec.ClientReqID, sec.ServerReqID, true)
			if err != nil {
				return err
			}
			defer reservations.closeFDs()
			if len(sec.Operations) > 0 && len(reservations.files) != 3 {
				return ErrUncertain
			}
			hasXFRM, hasTC := false, false
			for _, op := range sec.Operations {
				switch op.Kind {
				case "xfrm":
					hasXFRM = true
				case "tc":
					hasTC = true
				}
			}
			var xfrm scopedXFRMAccess
			if hasXFRM {
				xfrm, err = openScopedXFRM(namespace, cookie)
				if err != nil {
					return err
				}
				defer xfrm.Close()
				for _, op := range sec.Operations {
					if op.Kind != "xfrm" {
						continue
					}
					key, err := securityLedgerKey(sec, op)
					if err != nil {
						return err
					}
					snap, present, err := xfrm.Observe(ctx, key)
					if err != nil || present && !securitySnapshotMatches(sec, op, snap) {
						return ErrSecurityScope
					}
				}
			}
			var tc scopedTCAccess
			if hasTC && alive {
				spec := securityTCSpec{InterfaceIndex: k.index, Mark: sec.Mark, Token: sec.Token}
				for _, flow := range sec.Flows {
					spec.Flows = append(spec.Flows, securityTCFlow{Local: flow.Local, Remote: flow.Remote})
				}
				tc, err = openLinuxSecurityTC(namespace, cookie, spec)
				if err != nil {
					return err
				}
				defer tc.close()
				for _, op := range sec.Operations {
					if op.Kind != "tc" {
						continue
					}
					hash, present, err := tc.observe(tcLedgerOperation(op))
					if err != nil || present && hash != op.Hash {
						return ErrSecurityScope
					}
				}
			}
			if hasXFRM {
				for i := len(sec.Operations) - 1; i >= 0; i-- {
					op := sec.Operations[i]
					if op.Kind != "xfrm" {
						continue
					}
					key, err := securityLedgerKey(sec, op)
					if err != nil {
						return err
					}
					snap, present, err := xfrm.Observe(ctx, key)
					if err != nil || present && (!securitySnapshotMatches(sec, op, snap) || snap.Fingerprint != op.Hash) {
						return ErrSecurityScope
					}
					if present {
						if err := xfrm.Delete(ctx, key, op.Hash); err != nil {
							return ErrUncertain
						}
					}
				}
			}
			if tc != nil {
				for i := len(sec.Operations) - 1; i >= 0; i-- {
					op := sec.Operations[i]
					if op.Kind != "tc" {
						continue
					}
					hash, present, err := tc.observe(tcLedgerOperation(op))
					if err != nil || present && hash != op.Hash {
						return ErrSecurityScope
					}
					if present {
						if err := tc.remove(tcLedgerOperation(op), op.Hash); err != nil {
							return ErrUncertain
						}
					}
				}
			}
			if err := reservations.release(); err != nil {
				return err
			}
		}
		for i := len(record.Operations) - 1; i >= 0; i-- {
			op := record.Operations[i]
			if !op.Owned {
				continue
			}
			kind := strings.TrimPrefix(op.Kind, "remove-")
			if !alive && kind != "route" && kind != "rule" {
				continue
			}
			hash, _, err := k.cleanupObserve(ctx, alive, op)
			if errors.Is(err, ErrNetworkMissing) {
				continue
			}
			if err != nil || op.Hash == "" || hash != op.Hash {
				return ErrUncertain
			}
			if err := k.cleanupRemove(ctx, alive, op); err != nil {
				return ErrUncertain
			}
		}
		if err := k.tableFree(record.Table); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pendingCleanup != owner || c.record.Token != owner.token || !reflect.DeepEqual(c.record.Network, record) || len(c.networkHolds) != 0 || c.busy || c.storageFailed {
		return ErrChanged
	}
	next := c.record
	next.Network = nil
	return owner.pool.saveLocked(ctx, owner.selection.key, c, next)
}

// The injected opener is private and only supports synthetic/kernel fixtures.
func reopenPendingNetworkWith(ctx context.Context, owner *PendingBearerCleanup, open func(*BearerLease, int) (kernelNetworkDriver, error)) (*recoveredNetworkCleanup, error) {
	if owner == nil || owner.pool == nil || owner.claim == nil || open == nil {
		return nil, ErrSelection
	}
	c := owner.claim
	c.mu.Lock()
	r := c.record
	valid := c.adopted && c.pendingCleanup == owner && c.lock != nil && !c.busy && c.preparedAccess == nil &&
		!c.storageFailed && len(c.retained) == 0 && len(c.networkHolds) == 0 && r.Token == owner.token && r.Stage == "active" &&
		!r.Uncertain && r.Pending == "" && !r.SIMPending && !r.SIMUncertain && !r.RuntimePending && !r.RuntimeUncertain
	record := cloneNetworkClaim(r.Network)
	c.mu.Unlock()
	if !valid || !retryableNetworkCleanup(record) {
		return nil, ErrUncertain
	}
	if owner.pool.authorize(ctx, owner.selection) != nil {
		return nil, ErrDenied
	}
	bearer, err := owner.pool.owned(ctx, owner.selection, c)
	if err != nil {
		return nil, err
	}
	if !bearer.Connected || bearer.Suspended || !validConfiguration(bearer) {
		return nil, ErrChanged
	}
	configuration := BearerConfiguration{Interface: bearer.Interface, Addresses: append([]BearerAddress(nil), bearer.Addresses...)}
	if record.Configuration != bearerConfigurationKey(configuration) || record.Interface != configuration.Interface {
		return nil, ErrChanged
	}
	lease := &BearerLease{pool: owner.pool, selection: owner.selection, claim: c, token: owner.token, configuration: configuration}
	driver, err := open(lease, record.Table)
	if err != nil {
		return nil, err
	}
	name, index, namespace, anchor := driver.identity()
	if name != record.Interface || index != record.Index || namespace != record.Namespace || anchor != record.Anchor {
		driver.close()
		return nil, ErrChanged
	}
	n := &kernelNetworkLease{bearer: lease, driver: driver, record: record, gate: make(chan struct{}, 1), media: make(map[string]Endpoint)}
	if err := n.parent(ctx); err != nil {
		driver.close()
		return nil, err
	}
	c.mu.Lock()
	if c.pendingCleanup != owner || c.record.Token != owner.token || !reflect.DeepEqual(c.record.Network, record) || len(c.networkHolds) != 0 || c.busy || c.storageFailed {
		c.mu.Unlock()
		driver.close()
		return nil, ErrChanged
	}
	if c.networkHolds == nil {
		c.networkHolds = make(map[string]any)
	}
	c.networkHolds[record.Token] = n
	c.mu.Unlock()
	n.gate <- struct{}{}
	return &recoveredNetworkCleanup{network: n}, nil
}
