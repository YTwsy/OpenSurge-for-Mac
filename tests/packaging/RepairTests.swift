import Foundation

@main
struct RepairTests {
    static func main() throws {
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

        for (snapshot, failure, expected) in [
            (healthy, desktop, Action.done), (offline, preflight, .retryInstaller),
            (sample("disabled", "missing"), preflight, .settings),
            (sample("unloaded", "disabled"), desktop, .settings),
            (sample("conflict", "unloaded"), duringInstall, .blocked),
            (sample("ready", "occupied"), desktop, .blocked),
            (sample("unknown", "unloaded"), desktop, .blocked),
            (sample("unresponsive", "missing"), desktop, .blocked),
            (Diagnosis(""), desktop, .retryInstaller),
            (offline, duringInstall, .administrator)
        ] {
            let result = ServiceRepair.recover(failure, authorized: false, check: { snapshot }, helper: never, control: never)
            precondition(result.0.action(failure) == expected && result.1 == .none)
        }

        var steps = [offline, controlOnly, healthy]
        var calls = [String]()
        let restored = ServiceRepair.recover(duringInstall, authorized: true, check: { steps.removeFirst() },
            helper: { calls.append("helper"); return .repaired }, control: { calls.append("control"); return .repaired })
        precondition(calls == ["helper", "control"] && restored.0.action(duringInstall) == .done && restored.1 == .repaired)
        steps = [controlOnly, healthy]
        let automatic = ServiceRepair.recover(desktop, authorized: false, check: { steps.removeFirst() },
            helper: never, control: { .repaired })
        precondition(automatic.1 == .repaired)
        let failed = ServiceRepair.recover(desktop, authorized: false, check: { controlOnly }, helper: never, control: { .repaired })
        precondition(failed.1 == .failed)
        for outcome in [Outcome.cancelled, .unsafe, .failed] {
            let stopped = ServiceRepair.recover(desktop, authorized: true, check: { offline }, helper: { outcome }, control: never)
            precondition(stopped.1 == outcome)
        }
        let disabled = sample("disabled", "unloaded")
        _ = ServiceRepair.recover(desktop, authorized: true, check: { disabled }, helper: never, control: never)
        let injection = "test-secret /Users/fixture 192.0.2.1"
        let unsafe = Failure(["--step", injection, "--code", injection, "--job", injection])
        let report = Diagnosis("helper=\(injection)\ncontrolExit=\(injection)\nconfig=\(injection)").report(unsafe, .failed)
        precondition(!report.contains("test-secret") && !report.contains("/Users/") && !report.contains("192.0.2.1"))
        precondition(offline.report(duringInstall, .failed).contains("Installer exit: 5"))
        precondition(!ServiceRepair.trusted("/private/tmp/repair-helper.sh"))
        print("Installation Repair checks passed")
    }
}
