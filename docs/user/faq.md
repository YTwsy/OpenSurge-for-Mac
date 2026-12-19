# OpenSurge for Mac FAQ

This page covers common questions about reboot recovery, automatic
Mihomo recovery, lid-closed operation, local-Mac connectivity, TUN startup,
device identity, and per-device egress. Follow the
[OpenSurge for Mac App User Guide](app-user-guide.md) for the complete install
and DHCP recovery workflow.

## Why does OpenSurge require cleanup after macOS reboots?

OpenSurge does not treat a runtime state file left by the previous boot as an
automatically restored gateway. A reboot terminates dnsmasq and mihomo and
resets that run's PF/forwarding state; the recorded PIDs may also have been
reused by unrelated processes. On the dashboard or in **Network Settings**,
select **Safely Clear Old State**. OpenSurge recognizes the interrupted runtime,
does not signal the old PIDs, and does not change PF or forwarding owned by the
current boot. Follow the page to restore the network or start the complete
gateway again after cleanup. Do not use **Restart Mihomo only** in this state,
because DHCP/DNS, PF, and forwarding were not restored with it.

## Why did Mihomo refuse connections after the Mac woke up?

A `connection refused` error from `127.0.0.1:9090` means the local Mihomo
controller refused the connection. While the gateway is active, OpenSurge
automatically restarts Mihomo if two consecutive checks see this error. If the
Mihomo process has exited, OpenSurge starts recovery as soon as it detects the
exit. Each attempt validates the applied configuration, archives the old log,
and restarts Mihomo.

If the problem persists, OpenSurge waits at least 10 seconds after the first
attempt finishes and 30 seconds after the second. Two consecutive healthy
checks end the incident. If all three attempts fail to restore service,
**Connectivity** offers **Recover Mihomo** for a manual retry. Stopping the
gateway cancels pending retries. An interrupted runtime from a previous boot
requires **Safely Clear Old State** and a complete gateway restart.

With TUN enabled, **View TUN stack settings** is also available after
automatic recovery fails. You can [switch the TUN stack manually](app-user-guide.md#switch-the-tun-stack-manually)
to troubleshoot. A refused connection alone does not identify the stack as the cause.

## How can OpenSurge keep running while the MacBook lid is closed?

Enable **合盖保持运行** (Keep Running with Lid Closed) in the menu bar panel or
Web GUI sidebar. It temporarily disables system sleep, including idle and
lid-close sleep, independently of gateway state. The switch is off by default
and is not persisted. Quitting OpenSurge, losing the Control Service, or
rebooting the Mac releases OpenSurge's temporary ownership.

Plain `caffeinate` does not override lid-close sleep, so OpenSurge uses the
system-wide `pmset disablesleep` setting behind a live Helper lease and a
persistent ownership marker. It refuses to take ownership if another tool has
already disabled sleep. Lid-closed operation can significantly increase heat
and battery drain; never place a running Mac in an unventilated bag.

## Downstream devices work, but the Mac itself has no network access

If downstream DHCP, DNS, and transparent proxying work while the Mac has DNS or
connectivity failures, check for SafeDNS, DNS Proxy, content filtering, or
another Network Extension. Such software can disrupt only the Mac-local TUN DNS
path, so downstream success does not prove that local traffic is healthy.

After safely stopping the gateway and completing any required DHCP recovery,
open **Network Settings → Desired Network Configuration**, keep **mihomo TUN**
enabled, turn on **Mac local system-proxy coordination**, and save. On the next
start, OpenSurge points the current upstream network service's HTTP and HTTPS
proxy settings at the local mihomo mixed-port. Stop, startup rollback, or a
failed mihomo restart restores the pre-start settings.

This option is off by default. It affects only Mac applications that honor
system proxy settings, does not replace TUN, and does not change downstream
devices. OpenSurge refuses to start if HTTP/HTTPS proxying, PAC, or proxy
auto-discovery is already enabled, rather than overwriting an existing setup.
Identify the owner of those settings before changing them.

## TUN startup reports a conflict

During a real start, OpenSurge waits for mihomo to report TUN ready. If readiness
fails, it stops the attempted start, rolls back gateway state it owns, and tries
to include the conflicting route's interface or gateway in the error. A common
cause is another VPN, proxy, or Network Extension whose `utun` already owns the
default route.

Use the reported evidence to stop the conflicting global TUN or VPN, then retry.
Do not delete an interface merely because a `utun` exists, and do not run two
TUNs that both require the public default route. If the failure remains, collect
the current status, routes, and mihomo log from **Diagnostics**.

## Why is a device MAC unavailable, and what happens when switching to DHCP?

In same-LAN manual-gateway mode, OpenSurge supplements current traffic with the
macOS neighbor table on a best-effort basis. A device that has not communicated
with the Mac, an expired neighbor entry, client isolation, Proxy ARP, or
centralized forwarding can leave only an IPv4 observation. This is not by itself
proof of a macOS or OpenSurge regression.

Manual-gateway mode permits registration by fixed IPv4 alone, with MAC as
optional identity metadata. The main router must keep that IPv4 stable and must
not assign it to another device. When switching to DHCP takeover:

- If every registration already has a MAC, the switch proceeds without a
  migration dialog.
- If a unique current MAC is available for an IP-only device, the dialog shows
  it for confirmation before saving and switching.
- If a MAC remains unavailable, the dialog explains that the affected policies
  will pause in DHCP mode. You can inspect devices, switch while pausing those
  policies, or cancel.

Device records, Profiles, and rules are preserved. DHCP mode does not guess
identity from the old IPv4. Once the real MAC is known, open
**Devices → Register a device**, use the original fixed IPv4 to add that MAC,
save, and reload. Never invent a MAC address.

## How do I give each device an independent egress?

1. While the gateway is stopped and configuration is editable, open
   **Network Settings → Desired Network Configuration**, enable
   **Per-device policies**, and save.
2. Open **Devices → Register a device** and select a DHCP lease or currently
   observed device, or enter it manually.
3. Set **Device routing mode** to **Independent device egress** and choose the
   permitted egress candidates.
4. Save the device configuration and start or reload the gateway so its selector
   and rules become applied.
5. After application, use that device's egress selector on the Devices page to
   switch candidates. Selector changes normally affect new connections
   immediately and do not require changing the local-Mac routing mode.

**Follow gateway rules** continues to use the imported or managed global rules.
**Independent device egress** prioritizes the device's own public egress while
keeping LAN and private destinations direct. The local Mac's
**Rule / Fixed egress / Direct** control does not change downstream policies.

## How do I let one device bypass the OpenSurge gateway?

This option is available only in **Same-LAN DHCP takeover**. Confirm the
main-router gateway and DNS under **Network Settings**, then open
**Devices → Device egress**, change that device's routing mode to **IPv4 direct
via main router**, save, and reload. OpenSurge still reserves and assigns the
fixed IPv4, while DHCP sends that MAC the main router as its Router and DNS.

Reconnect the device after applying so the new IPv4 Router and DNS take effect.
Its IPv4 proxying, ordinary device rules, and OpenSurge traffic accounting are
paused; its Profile and rules return after switching back and renewing the
lease.

When downstream IPv6 is enabled, OpenSurge blocks IPv6 egress from that device
on the packet path without disabling IPv6 for other devices. The client may
still show a SLAAC address or RDNSS; this means **IPv6 egress blocked**, not
that IPv6 is absent. Disable the main-router RA/DHCPv6 or enforce RA Guard,
otherwise the client can bypass OpenSurge and use the main router over IPv6.
