# Host IMS restart cleanup

2026-10-26 implementation. The combined software run is complete, including
confirmed-journal recovery and changed/unknown-owner rejection. See the
[software verification](VERIFICATION_20261026.md). The subsequent
[real process-crash case](VERIFICATION_20261027_HOSTIMS_PROCESS.md) passed on the
original CT SIM with the same host namespace and surviving ModemManager.

A service-process restart does not prove that its IMS PDN, network objects or
XFRM/TC resources disappeared. The application now connects the private journal
to a cleanup-only recovery capability. It runs before preparing fresh Host IMS
access and when a stopped line still has a durable claim during a mode change.
The current line gate and device authorization remain in effect.
Startup and recovery use saved strong hardware anchors and live MM SIM metadata;
an old AT SIM snapshot cannot veto that lookup or silently select another card.
The inventory projection is copied rather than modifying shared discovery rows.

Recovery takes the equipment/process lock and checks the original daemon owner,
modem object, hardware/USB binding and SIM fingerprint. A confirmed network
record must also match its original bearer configuration, network namespace,
netdev index and sysfs anchor. Its private routing table is reused for reads and
deletes, never allocated again. Kernel objects are removed only through their
recorded keys and complete fingerprints. Borrowed addresses are not deleted.

Security recovery reopens the original reservation files and verifies their
tokens, permissions and process locks. It removes only the journaled XFRM/TC
objects, then the owned address/rule/routes, then disconnects and deletes the
exact original PDN. The claim clears with compare-and-swap only after cleanup.
The capability has no SIM authentication, socket, usable bearer or registration
surface. It never creates a PDN or new networking/security state to make an old
record look complete.

The factory roots one recovery owner per logical line. The owner and underlying
network/security workers survive a caller timeout. Repeated Stop/reconnect joins
or retries that same capability, and a late old closer cannot clear a successor
claim. Another modem keeps its own recovery and operation gates. Cleanup failure
keeps the shared backend alive for subsequent attempts.

Unknown bearer mutations, pending/uncertain SIM or runtime transactions, unknown
netlink ACKs, missing ownership hashes, changed objects, a changed service/SIM,
or missing security reservations remain fenced. There is no APN-based adoption,
modem reset, broad table flush or foreign-bearer deletion. A never-mutated
reservation can be cleared without touching the modem.

Cleanup read failures no longer permanently poison an acknowledged network
ledger. Legacy network records marked `uncertain` can resume cleanup only when
there is no pending mutation and every recorded operation has its complete
acknowledged fingerprint. Recovery still verifies the original owner, bearer,
namespace and netdev before reopening, then checks each object before deleting
it. This path grants cleanup only; it never restores registration or usable
access. Missing fingerprints, unknown mutation replies, storage failures and
changed objects continue to block cleanup. Regression coverage includes a
transient read failure, legacy-record recovery, foreign-resource preservation
and a lost delete acknowledgement that must remain blocked.

An acknowledged ModemManager `Core.Unsupported` or `Core.InvalidArgs` Connect
reply is also a definitive rejection. It permits removal of the exact newly
created disconnected bearer instead of leaving its claim permanently unknown.
Timeout, cancellation and lost D-Bus replies remain uncertain. In particular,
`Multiplexing required but not supported` must not trap later Stop attempts.

This recovers confirmed journals while the original daemon, bearer and kernel
identity are still provable. It does not infer ownership across an MM restart,
host reboot or replacement network namespace. A disconnected bearer whose
original network identity/configuration cannot be proved remains pending too.
Those conditions are explicit blocked states, not successful recovery. The
confirmed active-main-process case above has real firmware evidence; daemon/host
restart, unknown mutations and active carrier-call recovery remain separate.

Final verification includes confirmed network/security cleanup, process locks,
absent claims, staged/unknown operations, token/identity/configuration changes,
foreign resources, caller cancellation and late worker completion, old-closer
replay, two-modem independence, and the application startup/Stop handover.

2026-11-26 repair verification on the designated Linux host: the complete
Host IMS suite passed in private NET+MNT namespaces with private sysfs and
loopback enabled (245 passed, four explicitly gated cases skipped). The real
QDC507 completed a failed initial SIP registration, acknowledged cleanup and
automatic retry to `registered` with IMS/SMS ready. A subsequent service stop
completed in about two seconds, left no MM bearers and no Host IMS claim rows.
The following service start registered successfully on its first attempt and
again reached IMS/SMS ready; the health endpoint returned `ok`.
The obsolete journal from a dead MM owner was archived separately only after
checking that its original netdev/index and private routing scope were absent,
with no pending mutations or security ledger. That was a one-time operator
repair with a database backup, not automatic adoption across daemon generations.
