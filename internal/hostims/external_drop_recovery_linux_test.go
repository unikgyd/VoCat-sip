//go:build linux

package hostims

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/vishvananda/netlink"
)

func assertTableFree(t *testing.T, table int) {
	t.Helper()
	h, err := netlink.NewHandle()
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		routes, err := h.RouteListFiltered(family, &netlink.Route{Table: table}, netlink.RT_FILTER_TABLE)
		if err != nil || len(routes) != 0 {
			t.Fatalf("expected 0 routes in table %d (family=%d), got %d (err=%v)", table, family, len(routes), err)
		}
		rules, err := h.RuleList(family)
		if err != nil {
			t.Fatal(err)
		}
		for _, rule := range rules {
			if rule.Table == table {
				t.Fatalf("lingering rule in table %d (family=%d): %+v", table, family, rule)
			}
		}
	}
}

func TestNetworkAndBearerCleanupAfterExternalDisconnectAndLinkDown(t *testing.T) {
	ctx := context.Background()
	pool, backend, journal, selection := bearerFixture(t)
	bearer, driver, runtime, _ := networkModemFixture(t, true, pool, backend, journal, selection)
	network := networkPrepare(t, bearer, driver, runtime)

	link, err := netlink.LinkByIndex(driver.index)
	if err != nil {
		t.Fatal(err)
	}
	if err := netlink.LinkSetDown(link); err != nil {
		t.Fatal(err)
	}
	backend.mu.Lock()
	bSnap := backend.bearers[bearer.claim.record.Path]
	bSnap.Connected = false
	backend.bearers[bearer.claim.record.Path] = bSnap
	backend.mu.Unlock()

	if err := network.Close(ctx); err != nil {
		t.Fatalf("network close after external down/disconnect: %v", err)
	}
	if err := bearer.Close(ctx); err != nil {
		t.Fatalf("bearer close after external down/disconnect: %v", err)
	}
	if pool.HasPendingClaim(selection) {
		t.Fatal("claim remained after cleanup")
	}
	assertTableFree(t, network.record.Table)
	if backend.count("delete") != 1 {
		t.Fatalf("expected bearer delete count 1, got %d", backend.count("delete"))
	}
}

func TestNetworkAndBearerCleanupAfterExternalNetdevDeleteAndMMRestart(t *testing.T) {
	ctx := context.Background()
	pool, backend, journal, selection := bearerFixture(t)
	bearer, driver, runtime, _ := networkModemFixture(t, true, pool, backend, journal, selection)
	network := networkPrepare(t, bearer, driver, runtime)
	table := network.record.Table

	link, err := netlink.LinkByIndex(driver.index)
	if err != nil {
		t.Fatal(err)
	}
	if err := netlink.LinkDel(link); err != nil {
		t.Fatal(err)
	}
	backend.mu.Lock()
	m := backend.modems[selection.snapshot.Path]
	m.Owner = ":1.99"
	m.Bearers = nil
	backend.modems[selection.snapshot.Path] = m
	backend.mu.Unlock()

	if err := network.Close(ctx); err != nil {
		t.Fatalf("network close after external netdev delete and MM restart: %v", err)
	}
	assertTableFree(t, table)
	if err := bearer.Close(ctx); err != nil {
		t.Fatalf("bearer close after MM restart: %v", err)
	}
	if pool.HasPendingClaim(selection) {
		t.Fatal("claim remained after MM restart cleanup")
	}
	if backend.count("disconnect") != 0 || backend.count("delete") != 0 {
		t.Fatalf("touched replacement MM owner: disconnect=%d delete=%d", backend.count("disconnect"), backend.count("delete"))
	}

	nextSel, err := pool.Select(ctx, selection.snapshot.Path)
	if err != nil {
		t.Fatalf("select on restarted MM: %v", err)
	}
	nextLease, err := pool.Acquire(ctx, nextSel, BearerOptions{})
	if err != nil {
		t.Fatalf("re-acquire on restarted MM: %v", err)
	}
	if err := nextLease.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestBearerCleanupRetiresExternallyDeletedBearerSameOwner(t *testing.T) {
	ctx := context.Background()
	pool, backend, _, selection := bearerFixture(t)
	lease, err := pool.Acquire(ctx, selection, BearerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	backend.mu.Lock()
	m := backend.modems[selection.snapshot.Path]
	m.Bearers = nil
	backend.modems[selection.snapshot.Path] = m
	backend.mu.Unlock()

	if err := lease.Close(ctx); err != nil {
		t.Fatalf("expected clean retirement of deleted bearer, got %v", err)
	}
	if pool.HasPendingClaim(selection) || backend.count("disconnect") != 0 || backend.count("delete") != 0 {
		t.Fatal("claim remained or backend was mutated for already-deleted bearer")
	}
}

func TestDeadOwnerPendingNetworkRetiresAfterRestart(t *testing.T) {
	ctx := context.Background()
	pool, backend, journal, selection := bearerFixture(t)
	bearer, driver, runtime, _ := networkModemFixture(t, true, pool, backend, journal, selection)
	network := networkPrepare(t, bearer, driver, runtime)
	table := network.record.Table

	link, err := netlink.LinkByIndex(driver.index)
	if err != nil {
		t.Fatal(err)
	}
	if err := netlink.LinkDel(link); err != nil {
		t.Fatal(err)
	}

	backend.mu.Lock()
	m := backend.modems[selection.snapshot.Path]
	m.Owner = ":1.99"
	m.Bearers = nil
	backend.modems[selection.snapshot.Path] = m
	backend.mu.Unlock()

	pool2, sel2 := restartBearerPool(t, pool, backend, journal, selection)
	owner, err := pool2.RecoveryCleanup(ctx, sel2)
	if err != nil || owner == nil {
		t.Fatalf("RecoveryCleanup failed: owner=%v err=%v", owner, err)
	}
	if err := owner.Close(ctx); err != nil {
		t.Fatalf("dead-owner recovery close failed: %v", err)
	}
	if pool2.HasPendingClaim(sel2) {
		t.Fatal("pending claim remained after dead-owner recovery")
	}
	assertTableFree(t, table)
}

func TestDeadOwnerPendingNetworkRefusesSIMSwapConflictOrPending(t *testing.T) {
	for _, mode := range []string{"sim_swap", "conflict", "pending_op"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			pool, backend, journal, selection := bearerFixture(t)
			bearer, driver, runtime, _ := networkModemFixture(t, true, pool, backend, journal, selection)
			_ = networkPrepare(t, bearer, driver, runtime)

			link, err := netlink.LinkByIndex(driver.index)
			if err != nil {
				t.Fatal(err)
			}
			if err := netlink.LinkDel(link); err != nil {
				t.Fatal(err)
			}

			backend.mu.Lock()
			m := backend.modems[selection.snapshot.Path]
			m.Owner = ":1.99"
			switch mode {
			case "sim_swap":
				m.Bearers = nil
				m.Binding.ICCID = "8901000000000000099"
			case "conflict":
				m.Bearers = []string{"/org/freedesktop/ModemManager1/Bearer/99"}
				backend.bearers["/org/freedesktop/ModemManager1/Bearer/99"] = bearerSnapshot{
					Connected:  true,
					Properties: bearerProperties{APN: "ims", APNType: 4, IPFamily: 4, Multiplex: 3},
					Interface:  "qmapmux0.0",
					Addresses:  []BearerAddress{{Address: netip.MustParsePrefix("192.0.2.99/32")}},
				}
			case "pending_op":
				m.Bearers = nil
			}
			backend.modems[selection.snapshot.Path] = m
			backend.mu.Unlock()

			pool2, sel2 := restartBearerPool(t, pool, backend, journal, selection)
			owner, err := pool2.RecoveryCleanup(ctx, sel2)
			if err != nil || owner == nil {
				t.Fatalf("RecoveryCleanup: owner=%v err=%v", owner, err)
			}
			if mode == "pending_op" {
				owner.claim.mu.Lock()
				op := owner.claim.record.Network.Operations[0]
				op.Kind = "remove-" + op.Kind
				owner.claim.record.Network.Pending = &op
				owner.claim.mu.Unlock()
			}
			if err := owner.Close(ctx); !errors.Is(err, ErrUncertain) && !errors.Is(err, ErrChanged) && !errors.Is(err, ErrConflict) && err == nil {
				t.Fatalf("expected refusal in mode %s, got nil", mode)
			} else if err == nil {
				t.Fatalf("expected refusal in mode %s, got nil", mode)
			}
			if !pool2.HasPendingClaim(sel2) {
				t.Fatalf("claim was unexpectedly cleared in mode %s", mode)
			}
		})
	}
}

func multiplexedDownLinkFixture(t *testing.T) (context.Context, *BearerPool, *fakeBearerBackend, *memoryClaims, Selection, *BearerLease, *linuxNetworkKernel, netlink.Link, *kernelNetworkLease) {
	t.Helper()
	requireKernelNamespace(t)
	ctx := context.Background()
	pool, backend, journal, selection := bearerFixture(t)
	parentName := "par" + hashText(fmt.Sprint(t.Name(), networkFixtureSequence.Add(1)))[:8]
	parent := &netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: parentName}}
	if err := netlink.LinkAdd(parent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = netlink.LinkDel(parent) })
	if err := netlink.LinkSetUp(parent); err != nil {
		t.Fatal(err)
	}
	childName := "mux" + hashText(fmt.Sprint(t.Name(), networkFixtureSequence.Add(1)))[:8]
	child := &netlink.Macvlan{LinkAttrs: netlink.LinkAttrs{Name: childName, ParentIndex: parent.Attrs().Index}, Mode: netlink.MACVLAN_MODE_BRIDGE}
	if err := netlink.LinkAdd(child); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = netlink.LinkDel(child) })

	lease, err := pool.Acquire(ctx, selection, BearerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	config := BearerConfiguration{
		Interface: childName,
		Addresses: []BearerAddress{
			{Address: netip.MustParsePrefix("192.0.2.10/32"), MTU: 1500},
			{Address: netip.MustParsePrefix("2001:db8:1::10/128"), MTU: 1500},
		},
	}
	rt := Runtime{
		APN:   "ims",
		IPv4:  config.Addresses[0].Address,
		IPv6:  config.Addresses[1].Address,
		PCSCF: []netip.Addr{netip.MustParseAddr("198.51.100.20"), netip.MustParseAddr("2001:db8:2::20")},
	}
	lease.configuration = config
	backend.mu.Lock()
	snap := backend.bearers[lease.claim.record.Path]
	snap.Interface = childName
	snap.Addresses = append([]BearerAddress(nil), config.Addresses...)
	backend.bearers[lease.claim.record.Path] = snap
	backend.mu.Unlock()

	driver, err := openLinuxNetworkKernel(lease, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { driver.close() })

	network := networkPrepare(t, lease, driver, rt)
	return ctx, pool, backend, journal, selection, lease, driver, child, network
}

func TestMultiplexedDownLinkExternalLinkDownAndDeleteCleanup(t *testing.T) {
	requireKernelNamespace(t)
	for _, mode := range []string{"link_down", "link_del"} {
		t.Run(mode, func(t *testing.T) {
			ctx, pool, _, journal, selection, lease, _, child, network := multiplexedDownLinkFixture(t)
			table := network.record.Table
			if mode == "link_down" {
				if err := netlink.LinkSetDown(child); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := netlink.LinkDel(child); err != nil {
					t.Fatal(err)
				}
			}
			if err := network.Close(ctx); err != nil {
				t.Fatalf("network close (%s): %v", mode, err)
			}
			assertTableFree(t, table)
			if err := lease.Close(ctx); err != nil {
				t.Fatalf("bearer close (%s): %v", mode, err)
			}
			if pool.HasPendingClaim(selection) || len(journal.values) != 0 {
				t.Fatalf("claim remained after %s", mode)
			}
		})
	}
}

func TestDeadOwnerPendingNetworkRetiresWithListeningSecurityScope(t *testing.T) {
	ctx := context.Background()
	pool, backend, journal, selection := bearerFixture(t)
	bearer, driver, runtime, _ := networkModemFixture(t, true, pool, backend, journal, selection)
	network := networkPrepare(t, bearer, driver, runtime)
	table := network.record.Table
	secDir := filepath.Join(t.TempDir(), "reservations")
	sec, err := prepareKernelSecurityWith(ctx, network, secDir, func(r *securityClaim) (scopedXFRMAccess, scopedTCAccess, error) {
		return openKernelSecurityDrivers(driver, r)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sec.xfrm != nil {
			sec.xfrm.Close()
		}
		if sec.tc != nil {
			sec.tc.close()
		}
		if sec.reservations != nil {
			sec.reservations.closeFDs()
		}
	})

	link, err := netlink.LinkByIndex(driver.index)
	if err != nil {
		t.Fatal(err)
	}
	if err := netlink.LinkDel(link); err != nil {
		t.Fatal(err)
	}
	if sec.xfrm != nil {
		sec.xfrm.Close()
		sec.xfrm = nil
	}
	if sec.tc != nil {
		sec.tc.close()
		sec.tc = nil
	}
	if sec.reservations != nil {
		sec.reservations.closeFDs()
		sec.reservations = nil
	}

	backend.mu.Lock()
	m := backend.modems[selection.snapshot.Path]
	m.Owner = ":1.99"
	m.Bearers = nil
	backend.modems[selection.snapshot.Path] = m
	backend.mu.Unlock()

	pool2, sel2 := restartBearerPool(t, pool, backend, journal, selection)
	owner, err := pool2.RecoveryCleanup(ctx, sel2)
	if err != nil || owner == nil {
		t.Fatalf("RecoveryCleanup failed: owner=%v err=%v", owner, err)
	}
	if err := retireDeadOwnerPendingNetworkWith(ctx, owner, secDir); err != nil {
		t.Fatalf("retireDeadOwnerPendingNetworkWith failed: %v", err)
	}
	owner.networkRecovery = retiredNetworkCleanup{}
	if err := owner.Close(ctx); err != nil {
		t.Fatalf("owner.Close failed: %v", err)
	}
	if pool2.HasPendingClaim(sel2) {
		t.Fatal("pending claim remained after security-scoped dead-owner recovery")
	}
	assertTableFree(t, table)
	entries, err := os.ReadDir(secDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("security reservation files remained: entries=%v err=%v", entries, err)
	}
}

func TestDeadOwnerPendingNetworkRetiresLiveLinkWithListeningSecurityScope(t *testing.T) {
	ctx, pool, backend, journal, selection, _, driver, _, network := multiplexedDownLinkFixture(t)
	table := network.record.Table
	secDir := filepath.Join(t.TempDir(), "reservations")
	sec, err := prepareKernelSecurityWith(ctx, network, secDir, func(r *securityClaim) (scopedXFRMAccess, scopedTCAccess, error) {
		return openKernelSecurityDrivers(driver, r)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sec.xfrm != nil {
			sec.xfrm.Close()
		}
		if sec.tc != nil {
			sec.tc.close()
		}
		if sec.reservations != nil {
			sec.reservations.closeFDs()
		}
	})

	// Match the observed host state after docker + ModemManager restart:
	// keep the netdev UP with TC/routes/address intact, while deleting the
	// owned IPv6 rule so cleanup hits missing rule + live link + live TC.
	rules, err := driver.handle.RuleList(netlink.FAMILY_V6)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range rules {
		if rule.Table == table {
			if err := driver.handle.RuleDel(&rule); err != nil {
				t.Fatalf("RuleDel failed: %v", err)
			}
		}
	}

	if sec.xfrm != nil {
		sec.xfrm.Close()
		sec.xfrm = nil
	}
	if sec.tc != nil {
		sec.tc.close()
		sec.tc = nil
	}
	if sec.reservations != nil {
		sec.reservations.closeFDs()
		sec.reservations = nil
	}

	backend.mu.Lock()
	m := backend.modems[selection.snapshot.Path]
	m.Owner = ":1.99"
	m.Bearers = nil
	backend.modems[selection.snapshot.Path] = m
	backend.mu.Unlock()

	pool2, sel2 := restartBearerPool(t, pool, backend, journal, selection)
	owner, err := pool2.RecoveryCleanup(ctx, sel2)
	if err != nil || owner == nil {
		t.Fatalf("RecoveryCleanup failed: owner=%v err=%v", owner, err)
	}
	if err := retireDeadOwnerPendingNetworkWith(ctx, owner, secDir); err != nil {
		t.Fatalf("retireDeadOwnerPendingNetworkWith failed: %v", err)
	}
	owner.networkRecovery = retiredNetworkCleanup{}
	if err := owner.Close(ctx); err != nil {
		t.Fatalf("owner.Close failed: %v", err)
	}
	if pool2.HasPendingClaim(sel2) {
		t.Fatal("pending claim remained after live-link security-scoped dead-owner recovery")
	}
	assertTableFree(t, table)
	entries, err := os.ReadDir(secDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("security reservation files remained: entries=%v err=%v", entries, err)
	}
	link, err := netlink.LinkByIndex(driver.index)
	if err != nil {
		t.Fatalf("expected live link to remain present: %v", err)
	}
	if link.Attrs().Flags&net.FlagUp != 0 {
		t.Fatalf("expected link to be brought DOWN, flags=%v", link.Attrs().Flags)
	}
	addrs, err := netlink.AddrList(link, netlink.FAMILY_ALL)
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		if addr.IP != nil && !addr.IP.IsLinkLocalUnicast() {
			t.Fatalf("non-link-local address remained on interface: %+v", addr)
		}
	}
	qdiscs, err := netlink.QdiscList(link)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range qdiscs {
		if q.Type() == "clsact" {
			t.Fatalf("clsact qdisc remained on interface: %+v", q)
		}
	}
}

func TestDeadOwnerPendingNetworkRetiresAfterHostReboot(t *testing.T) {
	ctx := context.Background()
	bootFile := filepath.Join(t.TempDir(), "boot_id")
	if err := os.WriteFile(bootFile, []byte("11111111-1111-4111-8111-111111111111\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prevBootPath := kernelBootIDPath
	kernelBootIDPath = bootFile
	t.Cleanup(func() { kernelBootIDPath = prevBootPath })

	pool, backend, journal, selection := bearerFixture(t)
	bearer, driver, runtime, _ := networkModemFixture(t, true, pool, backend, journal, selection)
	network := networkPrepare(t, bearer, driver, runtime)
	table := network.record.Table
	secDir := filepath.Join(t.TempDir(), "reservations")
	sec, err := prepareKernelSecurityWith(ctx, network, secDir, func(r *securityClaim) (scopedXFRMAccess, scopedTCAccess, error) {
		return openKernelSecurityDrivers(driver, r)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sec.xfrm != nil {
			sec.xfrm.Close()
		}
		if sec.tc != nil {
			sec.tc.close()
		}
		if sec.reservations != nil {
			sec.reservations.closeFDs()
		}
	})

	if sec.xfrm != nil {
		sec.xfrm.Close()
		sec.xfrm = nil
	}
	if sec.tc != nil {
		sec.tc.close()
		sec.tc = nil
	}
	if sec.reservations != nil {
		sec.reservations.closeFDs()
		sec.reservations = nil
	}

	link, err := netlink.LinkByIndex(driver.index)
	if err != nil {
		t.Fatal(err)
	}
	if err := netlink.LinkDel(link); err != nil {
		t.Fatal(err)
	}
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		rules, err := driver.handle.RuleList(family)
		if err != nil {
			t.Fatal(err)
		}
		for _, rule := range rules {
			if rule.Table == table {
				if err := driver.handle.RuleDel(&rule); err != nil {
					t.Fatalf("RuleDel failed: %v", err)
				}
			}
		}
	}

	// Simulate tmpfs wipe of /run/lock and a new kernel boot_id with identical
	// /proc/self/ns/net Dev:Ino.
	entries, err := os.ReadDir(secDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(secDir, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(bootFile, []byte("22222222-2222-4222-8222-222222222222\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	backend.mu.Lock()
	m := backend.modems[selection.snapshot.Path]
	m.Owner = ":1.99"
	m.Bearers = nil
	backend.modems[selection.snapshot.Path] = m
	backend.mu.Unlock()

	pool2, sel2 := restartBearerPool(t, pool, backend, journal, selection)
	owner, err := pool2.RecoveryCleanup(ctx, sel2)
	if err != nil || owner == nil {
		t.Fatalf("RecoveryCleanup failed: owner=%v err=%v", owner, err)
	}
	if err := retireDeadOwnerPendingNetworkWith(ctx, owner, secDir); err != nil {
		t.Fatalf("retireDeadOwnerPendingNetworkWith failed: %v", err)
	}
	owner.networkRecovery = retiredNetworkCleanup{}
	if err := owner.Close(ctx); err != nil {
		t.Fatalf("owner.Close failed: %v", err)
	}
	if pool2.HasPendingClaim(sel2) || len(journal.values) != 0 {
		t.Fatalf("pending claim remained after host reboot recovery: claims=%d", len(journal.values))
	}
}

