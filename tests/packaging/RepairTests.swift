import Foundation

@main
struct RepairTests {
    // test_installer.py supplies a relocated probe and isolated launchd. Evaluate
    // the real decision loop but never pass AppleScript to the operating system.
    static func exerciseFixture(_ directory: String) {
        let failure = Failure(["--stage", "preinstall", "--step", "disabled", "--job", "helper", "--code", "1"])
        let never: () -> Outcome = { fatalError("must not register before installing") }
        let (after, outcome) = ServiceRepair.recover(failure, approved: .enable(.both), check: {
            let (status, fields) = ServiceRepair.run("/bin/bash", [directory + "/scripts/services.sh", "check"])
            precondition(status == 0)
            return Diagnosis(fields)
        }, helper: never, control: never, run: { executable, args in
            let shim = directory + "/commands/launchctl"
            if executable == "/usr/bin/osascript" {
                precondition(args[1].contains("exec /bin/launchctl enable system/com.opensurge.helper"))
                return (ServiceRepair.run(shim, ["enable", "system/com.opensurge.helper"]).0, "ok")
            }
            precondition(executable == "/bin/launchctl" && args == ["enable", "gui/\(getuid())/com.opensurge.control"])
            return ServiceRepair.run(shim, ["enable", "gui/501/com.opensurge.control"])
        })
        precondition(outcome == .enabled && after.action(failure) == .retryInstaller && !after.files)
        precondition(after.helper == .missing && after.control == .missing)
    }

    static func main() throws {
        if CommandLine.arguments.count == 3 && CommandLine.arguments[1] == "--fixture" {
            return exerciseFixture(CommandLine.arguments[2])
        }
        let desktop = Failure([])
        let duringInstall = Failure(["--stage", "postinstall", "--step", "bootstrap", "--job", "helper", "--code", "5"])
        let preflight = Failure(["--stage", "preinstall", "--step", "preflight"])
        func sample(_ helper: String, _ control: String) -> Diagnosis {
            Diagnosis("files=present\nhelper=\(helper)\ncontrol=\(control)\nhelperExit=78")
        }
        let healthy = sample("ready", "ready")
        let offline = sample("unloaded", "missing")
        let controlOnly = sample("ready", "unloaded")
        let never: () -> Outcome = { fatalError("unexpected mutation or prompt") }

        let neverRun: ServiceRepair.Runner = { _, _ in fatalError("unexpected enable command") }
        let early = Failure(["--stage", "preinstall", "--step", "disabled", "--job", "helper", "--code", "1"])
        let both = Diagnosis("helper=disabled\ncontrol=disabled")
        let remaining = Diagnosis("helper=missing\ncontrol=disabled")
        let cleared = Diagnosis("helper=missing\ncontrol=missing")
        for (snapshot, failure, expected) in [
            (both, early, Action.enable(.both)), (remaining, early, .enable(.control)),
            (both, Failure(["--step", "account"]), .retryInstaller),
            (both, Failure(["--step", "gateway"]), .retryInstaller),
            (sample("unknown", "disabled"), early, .blocked), (sample("disabled", "conflict"), early, .blocked),
            (sample("conflict", "disabled"), early, .blocked), (sample("disabled", "occupied"), early, .blocked),
            (healthy, desktop, .done), (offline, preflight, .retryInstaller),
            (sample("disabled", "missing"), preflight, .enable(.helper)),
            (sample("unloaded", "disabled"), desktop, .enable(.control)),
            (sample("conflict", "unloaded"), duringInstall, .blocked),
            (sample("ready", "occupied"), desktop, .blocked),
            (sample("unknown", "unloaded"), desktop, .blocked),
            (sample("unresponsive", "missing"), desktop, .blocked),
            (Diagnosis(""), desktop, .blocked),
            (offline, duringInstall, .administrator)
        ] {
            let result = ServiceRepair.recover(failure, check: { snapshot }, helper: never, control: never, run: neverRun)
            precondition(result.0.action(failure) == expected && result.1 == .none)
        }

        var steps = [offline, controlOnly, healthy]
        var calls = [String]()
        let restored = ServiceRepair.recover(duringInstall, approved: .administrator, check: { steps.removeFirst() },
            helper: { calls.append("helper"); return .repaired }, control: { calls.append("control"); return .repaired })
        precondition(calls == ["helper", "control"] && restored.0.action(duringInstall) == .done && restored.1 == .repaired)
        steps = [controlOnly, healthy]
        let automatic = ServiceRepair.recover(desktop, check: { steps.removeFirst() },
            helper: never, control: { .repaired })
        precondition(automatic.1 == .repaired)
        let failed = ServiceRepair.recover(desktop, check: { controlOnly }, helper: never, control: { .repaired })
        precondition(failed.1 == .failed)
        for outcome in [Outcome.cancelled, .unsafe, .failed] {
            let stopped = ServiceRepair.recover(desktop, approved: .administrator, check: { offline }, helper: { outcome }, control: never)
            precondition(stopped.1 == outcome)
        }
        // A new disabled service or a change of operation invalidates consent.
        for (approval, now) in [(Action.administrator, both), (.enable(.helper), both),
                                (.enable(.both), remaining), (.enable(.control), offline),
                                (.enable(.control), controlOnly), (.enable(.both), sample("conflict", "disabled"))] {
            let result = ServiceRepair.recover(desktop, approved: approval, check: { now },
                                               helper: never, control: never, run: neverRun)
            precondition(result.1 == .changed)
        }

        // Record the exact operations without invoking osascript or launchctl.
        func enable(_ approval: EnableScope, _ snapshots: [Diagnosis], _ expected: [String],
                    _ outcome: Outcome, failure: Failure = early, adminStatus: Int32 = 0,
                    response: String = "ok\n", userStatus: Int32 = 0, autoRepair: Bool = false) -> Diagnosis {
            var states = snapshots
            var operations = [String]()
            let result = ServiceRepair.recover(failure, approved: .enable(approval),
                check: { states.removeFirst() }, helper: never, control: {
                    precondition(autoRepair)
                    operations.append("register")
                    return .repaired
                }, run: { executable, arguments in
                    switch executable {
                    case "/usr/bin/osascript":
                        precondition(arguments.count == 2 && arguments[0] == "-e")
                        let command = arguments[1]
                        precondition(command.contains(#"do shell script "exec /bin/launchctl enable system/com.opensurge.helper" with administrator privileges"#))
                        precondition(!command.contains("control") && !command.contains("repair-helper.sh"))
                        operations.append("helper")
                        return (adminStatus, response)
                    case "/bin/launchctl":
                        precondition(arguments == ["enable", "gui/\(getuid())/com.opensurge.control"])
                        operations.append("control")
                        return (userStatus, "")
                    default: fatalError("unexpected command")
                    }
                })
            precondition(states.isEmpty && operations == expected && result.1 == outcome)
            return result.0
        }

        // #134: nothing installed, preinstall reported only the first disabled job.
        let retry = enable(.both, [both, remaining, cleared], ["helper", "control"], .enabled)
        precondition(!retry.files && retry.action(early) == .retryInstaller)
        precondition(retry.report(early, .enabled).contains("Repair: enabled"))
        _ = enable(.both, [both, both], ["helper"], .cancelled, response: "cancelled\n")
        _ = enable(.both, [both, both], ["helper"], .helperEnableFailed, adminStatus: 1)
        _ = enable(.both, [both, both], ["helper"], .stillDisabled)
        _ = enable(.both, [both, sample("unknown", "disabled")], ["helper"], .unverified)
        _ = enable(.both, [both, sample("ready", "conflict")], ["helper"], .unverified)
        _ = enable(.both, [both, cleared], ["helper"], .changed)
        let partial = enable(.both, [both, remaining, remaining], ["helper", "control"], .controlEnableFailed, userStatus: 77)
        precondition(partial.action(early) == .enable(.control))
        precondition(partial.report(early, .controlEnableFailed).contains("Repair: controlEnableFailed"))
        _ = enable(.control, [partial, cleared], ["control"], .enabled)
        _ = enable(.control, [remaining, remaining], ["control"], .stillDisabled)
        _ = enable(.control, [remaining, Diagnosis("")], ["control"], .unverified)
        _ = enable(.control, [remaining, sample("disabled", "missing")], ["control"], .changed)
        // No privilege reuse for an installed helper. Only a ready helper permits
        // automatic registration of an enabled user service after installation.
        let next = enable(.helper, [sample("disabled", "missing"), offline], ["helper"], .enabled, failure: desktop)
        precondition(next.action(desktop) == .administrator)
        _ = enable(.control, [sample("ready", "disabled"), controlOnly, healthy], ["control", "register"],
                   .repaired, failure: duringInstall, autoRepair: true)
        _ = enable(.control, [sample("ready", "disabled"), controlOnly], ["control"], .enabled)

        let injection = "test-secret /Users/fixture 192.0.2.1"
        let unsafe = Failure(["--step", injection, "--code", injection, "--job", injection])
        let report = Diagnosis("helper=\(injection)\ncontrolExit=\(injection)\nconfig=\(injection)").report(unsafe, .failed)
        precondition(!report.contains("test-secret") && !report.contains("/Users/") && !report.contains("192.0.2.1"))
        precondition(offline.report(duringInstall, .failed).contains("Installer exit: 5"))
        precondition(!ServiceRepair.trusted("/private/tmp/repair-helper.sh"))
        print("Installation Repair checks passed")
    }
}
