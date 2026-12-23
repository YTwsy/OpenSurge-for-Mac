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
enum Action { case settings, administrator, repairControl, retryInstaller, blocked, done }
enum Outcome: String { case none, cancelled, failed, repaired, unsafe }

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

    func action(_ failure: Failure) -> Action {
        if failure.step == .gateway || failure.step == .account { return .retryInstaller }
        if helper == .disabled || control == .disabled { return .settings }
        if helper == .conflict || control == .conflict || control == .occupied { return .blocked }
        if failure.stage == .preinstall || failure.step == .files { return .retryInstaller }
        if !files { return .retryInstaller }
        if helper == .unknown || control == .unknown { return .blocked }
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

    private static func run(_ executable: String, _ arguments: [String]) -> (Int32, String) {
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

    static func repairHelper() -> Outcome {
        guard trusted(script) else { return .unsafe }
        // Fixed, validated system script. No path, argument or input from the UI.
        let command = """
        try
            do shell script "exec '\(script)'" with administrator privileges
            return "ok"
        on error number -128
            return "cancelled"
        end try
        """
        let (status, response) = run("/usr/bin/osascript", ["-e", command])
        guard status == 0 else { return .failed }
        return response.hasPrefix("cancelled") ? .cancelled : .repaired
    }

    // Recheck on every click, including after authorization. A stale UI must
    // never turn a refresh into an elevation prompt.
    static func recover(_ failure: Failure, authorized: Bool, check: () -> Diagnosis = check,
                        helper: () -> Outcome = repairHelper, control: () -> Outcome = repairControl) -> (Diagnosis, Outcome) {
        var current = check()
        var outcome = Outcome.none
        if authorized && current.action(failure) == .administrator {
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
