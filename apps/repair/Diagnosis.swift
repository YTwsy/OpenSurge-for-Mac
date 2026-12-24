import Foundation

enum ServiceState: String {
    case ready, disabled, conflict, occupied, missing, stopped, unloaded, unresponsive, unknown

    var repairable: Bool { self == .missing || self == .stopped || self == .unloaded }
}

enum Step: String {
    case account, gateway, shutdown, preflight, bootout, validation, bootstrap, readiness, disabled, conflict, files, none
}

enum Stage: String { case preinstall, postinstall, desktop }
enum Job: String { case helper, control, none }
enum EnableScope { case helper, control, both }
enum Action: Equatable { case enable(EnableScope), administrator, repairControl, retryInstaller, blocked, done }
enum Outcome: String {
    case none, cancelled, failed, repaired, unsafe
    case changed, helperEnableFailed, controlEnableFailed, stillDisabled, unverified, enabled
}

struct Failure {
    let stage: Stage
    let step: Step
    let job: Job
    let code: UInt8?

    init(_ arguments: [String]) {
        func value(_ key: String) -> String {
            guard let i = arguments.firstIndex(of: key), i + 1 < arguments.count else { return "" }
            return arguments[i + 1]
        }
        stage = Stage(rawValue: value("--stage")) ?? .desktop
        step = Step(rawValue: value("--step")) ?? .none
        job = Job(rawValue: value("--job")) ?? .none
        code = UInt8(value("--code"))
    }
}

struct Diagnosis {
    let helper: ServiceState
    let control: ServiceState
    let files: Bool
    let helperExit: UInt8?
    let controlExit: UInt8?

    init(_ output: String) {
        let rows = output.split(separator: "\n")
        func field(_ key: String) -> String {
            guard let row = rows.first(where: { $0.hasPrefix(key + "=") }) else { return "" }
            return String(row.dropFirst(key.count + 1))
        }
        helper = ServiceState(rawValue: field("helper")) ?? .unknown
        control = ServiceState(rawValue: field("control")) ?? .unknown
        files = field("files") == "present"
        helperExit = UInt8(field("helperExit"))
        controlExit = UInt8(field("controlExit"))
    }

    var verifiable: Bool {
        helper != .unknown && control != .unknown && helper != .conflict && control != .conflict
    }

    func action(_ failure: Failure) -> Action {
        if failure.step == .gateway || failure.step == .account { return .retryInstaller }
        if !verifiable || control == .occupied { return .blocked }
        // A previous installation can leave overrides even when no files remain.
        if helper == .disabled { return .enable(control == .disabled ? .both : .helper) }
        if control == .disabled { return .enable(.control) }
        if failure.stage == .preinstall || failure.step == .files || !files { return .retryInstaller }
        if helper.repairable { return .administrator }
        if helper != .ready { return .blocked }
        if control.repairable { return .repairControl }
        return control == .ready ? .done : .blocked
    }

    // Only allow typed fields. Never bundle logs, service dumps, user data,
    // paths, network addresses or raw command output.
    func report(_ failure: Failure, _ outcome: Outcome) -> String {
        let os = ProcessInfo.processInfo.operatingSystemVersion
        let version = Bundle.main.object(forInfoDictionaryKey: "OpenSurgeReleaseTag") as? String ?? "unknown"
        #if arch(arm64)
        let arch = "arm64"
        #else
        let arch = "x86_64"
        #endif
        func number(_ n: UInt8?) -> String { n.map(String.init) ?? "unknown" }
        return """
        OpenSurge for Mac | Installation diagnostics
        Version: \(version)
        macOS: \(os.majorVersion).\(os.minorVersion).\(os.patchVersion) (\(arch))
        Stage: \(failure.stage.rawValue)
        Step: \(failure.step.rawValue)
        Service: \(failure.job.rawValue)
        Installer exit: \(number(failure.code))
        Required files present: \(files)
        Helper: \(helper.rawValue) (last exit: \(number(helperExit)))
        Control: \(control.rawValue) (last exit: \(number(controlExit)))
        Repair: \(outcome.rawValue)
        """
    }
}

enum ServiceRepair {
    static let script = "/Library/Application Support/OpenSurge/share/repair-helper.sh"

    static func trusted(_ path: String) -> Bool {
        var url = URL(fileURLWithPath: path)
        while url.path != "/" {
            var info = stat()
            guard lstat(url.path, &info) == 0, info.st_uid == 0, info.st_mode & 0o022 == 0 else { return false }
            if url.path == path {
                guard info.st_mode & S_IFMT == S_IFREG, info.st_mode & 0o100 != 0 else { return false }
            } else if info.st_mode & S_IFMT != S_IFDIR { return false }
            url.deleteLastPathComponent()
        }
        return true
    }

    static func run(_ executable: String, _ arguments: [String]) -> (Int32, String) {
        let task = Process()
        task.executableURL = URL(fileURLWithPath: executable)
        task.arguments = arguments
        task.standardInput = FileHandle.nullDevice
        task.standardError = FileHandle.nullDevice
        let pipe = Pipe()
        task.standardOutput = pipe
        do { try task.run() } catch { return (-1, "") }
        let data = pipe.fileHandleForReading.readDataToEndOfFile()
        task.waitUntilExit()
        return (task.terminationStatus, String(decoding: data, as: UTF8.self))
    }

    static func check() -> Diagnosis {
        guard let script = Bundle.main.path(forResource: "services", ofType: "sh") else { return Diagnosis("") }
        let (status, text) = run("/bin/bash", [script, "check"])
        return Diagnosis(status == 0 ? text : "")
    }

    static func repairControl() -> Outcome {
        guard let script = Bundle.main.path(forResource: "services", ofType: "sh") else { return .failed }
        return run("/bin/bash", [script, "control"]).0 == 0 ? .repaired : .failed
    }

    typealias Runner = (String, [String]) -> (Int32, String)

    // The preinstall path has no trusted installed script. Never elevate the
    // temporary app, its resources, or a command from the installer arguments.
    private enum AdminOperation { case enableHelper, repairHelper }

    private static func administrator(_ operation: AdminOperation, run: Runner) -> Outcome {
        let shell: String
        switch operation {
        case .repairHelper:
            guard trusted(script) else { return .unsafe }
            shell = "exec '\(script)'"
        case .enableHelper:
            shell = "exec /bin/launchctl enable system/com.opensurge.helper"
        }
        let command = """
        try
            do shell script "\(shell)" with administrator privileges
            return "ok"
        on error number -128
            return "cancelled"
        end try
        """
        let (status, response) = run("/usr/bin/osascript", ["-e", command])
        guard status == 0 else { return .failed }
        switch response.trimmingCharacters(in: .whitespacesAndNewlines) {
        case "cancelled": return .cancelled
        case "ok": return .repaired
        default: return .failed
        }
    }

    static func repairHelper() -> Outcome { administrator(.repairHelper, run: run) }

    private static func enable(_ scope: EnableScope, for failure: Failure, current: inout Diagnosis,
                               check: () -> Diagnosis, run: Runner) -> Outcome {
        guard getuid() != 0, getuid() == geteuid() else { return .unsafe }
        if scope != .control {
            let result = administrator(.enableHelper, run: run)
            current = check()
            if result == .cancelled { return .cancelled }
            guard result == .repaired else { return .helperEnableFailed }
            guard current.verifiable else { return .unverified }
            if current.helper == .disabled { return .stillDisabled }
        }
        if scope != .helper {
            // Check the remaining scope again after the macOS prompt.
            guard current.action(failure) == .enable(.control) else { return .changed }
            let result = run("/bin/launchctl", ["enable", "gui/\(getuid())/com.opensurge.control"])
            current = check()
            guard result.0 == 0 else { return .controlEnableFailed }
            guard current.verifiable else { return .unverified }
            if current.control == .disabled { return .stillDisabled }
        }
        if current.helper == .disabled || current.control == .disabled { return .changed }
        return .enabled
    }

    // The argument identifies exactly what was displayed when the user confirmed.
    // Refresh, enablement and installed helper repair never share approval.
    static func recover(_ failure: Failure, approved: Action? = nil, check: () -> Diagnosis = check,
                        helper: () -> Outcome = repairHelper, control: () -> Outcome = repairControl,
                        run: Runner = run) -> (Diagnosis, Outcome) {
        var current = check()
        var outcome = Outcome.none
        if let approved, approved != current.action(failure) { return (current, .changed) }
        if case let .enable(scope) = approved {
            outcome = enable(scope, for: failure, current: &current, check: check, run: run)
            guard outcome == .enabled else { return (current, outcome) }
        } else if approved == .administrator {
            outcome = helper()
            current = check()
            guard outcome == .repaired else { return (current, outcome) }
        }
        if current.action(failure) == .repairControl {
            outcome = control()
            current = check()
        }
        if outcome == .repaired && current.action(failure) != .done { outcome = .failed }
        return (current, outcome)
    }
}
