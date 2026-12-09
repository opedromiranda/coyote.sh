//
//  TunnelStore.swift
//  Coyote
//
//  Saved tunnels (kept between launches) and their live state (not kept).
//

import AppKit
import Foundation

/// A tunnel the user configured. Kept between launches.
struct SavedTunnel: Codable, Identifiable, Hashable {
    var id = UUID()
    /// What the user calls this tunnel, e.g. "Scraps dev server".
    var label: String = ""
    /// "3000" or "host:port".
    var local: String
    /// Reserved subdomain to ask for; empty means a random one.
    var subdomain: String = ""
    var startAtLaunch = false
    var lastRun: Date?

    /// The label, or a sensible stand-in for tunnels saved without one.
    var name: String {
        let l = label.trimmingCharacters(in: .whitespaces)
        if !l.isEmpty { return l }
        return subdomain.isEmpty ? "Port \(local)" : subdomain
    }

    init(label: String = "", local: String, subdomain: String = "", startAtLaunch: Bool = false) {
        self.label = label
        self.local = local
        self.subdomain = subdomain
        self.startAtLaunch = startAtLaunch
    }

    /// "localhost:3000" for a bare port, otherwise the address as typed.
    var localDisplay: String {
        local.contains(":") ? local : "localhost:\(local)"
    }

    var portLabel: String {
        local.contains(":") ? local : ":\(local)"
    }
}

enum TunnelPhase: Equatable {
    case stopped
    case connecting
    case live
    case reconnecting(retryAt: Date?)
    case failed

    var isRunning: Bool {
        switch self {
        case .stopped, .failed: false
        default: true
        }
    }
}

struct RequestRecord: Identifiable, Equatable {
    /// Unique for the app's run; the engine's own number restarts with each tunnel run.
    let id: Int
    let number: Int64
    let time: Date
    let method: String
    let path: String
    var status: Int?
    var elapsed: Duration?

    var isDone: Bool { status != nil }
}

/// Live state of one tunnel while the app runs. Never persisted.
struct TunnelRuntime: Equatable {
    var phase: TunnelPhase = .stopped
    var url: URL?
    var liveSince: Date?
    var lastError: EngineError?
    var requests: [RequestRecord] = []
    var totalRequests = 0
    /// Bumped per request arrival / completion; drives the seam pulse.
    var arrivals = 0
    var completions: [Int] = []
}

@Observable
final class TunnelStore {
    static let maxRequests = 500

    private let engine: Engine
    private(set) var tunnels: [SavedTunnel] = []
    private(set) var runtime: [UUID: TunnelRuntime] = [:]
    /// Tunnels whose URL should go to the clipboard the moment they are live.
    private var copyWhenReady: Set<UUID> = []
    private var nextRequestID = 0
    private var startedAtLaunch = false

    /// Reserved subdomains, for the editor's picker. Empty on Free.
    private(set) var reservations: [String] = []
    private(set) var reservationsError: String?

    var lastCopied: (id: UUID, at: Date)?
    var startError: (id: UUID, message: String)?

    init(engine: Engine) {
        self.engine = engine
        load()
        Task { [weak self, events = engine.events] in
            for await event in events {
                self?.apply(event)
            }
        }
    }

    // MARK: Queries

    func runtime(for id: UUID) -> TunnelRuntime { runtime[id] ?? TunnelRuntime() }
    func tunnel(_ id: UUID) -> SavedTunnel? { tunnels.first { $0.id == id } }
    var running: [SavedTunnel] { tunnels.filter { runtime(for: $0.id).phase.isRunning } }
    var idle: [SavedTunnel] { tunnels.filter { !runtime(for: $0.id).phase.isRunning } }
    var liveCount: Int { tunnels.filter { runtime(for: $0.id).phase == .live }.count }

    // MARK: Account

    /// Called after every successful sign-in: refreshes the reserved names and,
    /// the first time, starts the tunnels marked to start with the app.
    func signedIn(as account: Account) async {
        if !startedAtLaunch {
            startedAtLaunch = true
            for tunnel in tunnels where tunnel.startAtLaunch {
                start(tunnel.id)
            }
        }
        await refreshReservations(isPro: account.plan == .pro)
    }

    func refreshReservations(isPro: Bool) async {
        guard isPro else {
            reservations = []
            reservationsError = nil
            return
        }
        do {
            reservations = try await engine.reservations().reservations.map(\.subdomain)
            reservationsError = nil
        } catch {
            reservationsError = error.localizedDescription
        }
    }

    // MARK: Tunnels

    @discardableResult
    func add(_ tunnel: SavedTunnel, start shouldStart: Bool) -> UUID {
        tunnels.append(tunnel)
        save()
        if shouldStart { start(tunnel.id) }
        return tunnel.id
    }

    /// Exposes a port right away with a random subdomain and copies its URL when live.
    @discardableResult
    func quickExpose(_ local: String) -> UUID {
        let id = add(SavedTunnel(label: "Port \(local)", local: local), start: false)
        copyWhenReady.insert(id)
        start(id)
        return id
    }

    func update(_ tunnel: SavedTunnel) {
        guard let i = tunnels.firstIndex(where: { $0.id == tunnel.id }) else { return }
        let old = tunnels[i]
        tunnels[i] = tunnel
        save()
        // Address or subdomain changed on a running tunnel: starting it again
        // reconnects with the new settings.
        if runtime(for: tunnel.id).phase.isRunning, old.local != tunnel.local || old.subdomain != tunnel.subdomain {
            start(tunnel.id)
        }
    }

    func delete(_ id: UUID) {
        Task { await engine.stopTunnel(id: id.uuidString) }
        tunnels.removeAll { $0.id == id }
        runtime[id] = nil
        save()
    }

    func start(_ id: UUID) {
        guard let i = tunnels.firstIndex(where: { $0.id == id }) else { return }
        let tunnel = tunnels[i]
        var rt = runtime(for: id)
        rt.phase = .connecting
        rt.lastError = nil
        rt.url = nil
        runtime[id] = rt
        tunnels[i].lastRun = .now
        save()

        Task {
            do {
                try await engine.startTunnel(id: id.uuidString, local: tunnel.local,
                                             subdomain: tunnel.subdomain.isEmpty ? nil : tunnel.subdomain)
            } catch {
                let problem = error as? EngineError ?? .unavailable(error.localizedDescription)
                runtime[id]?.phase = .failed
                runtime[id]?.lastError = problem
                startError = (id, problem.message)
            }
        }
    }

    func stop(_ id: UUID) {
        copyWhenReady.remove(id)
        Task { await engine.stopTunnel(id: id.uuidString) }
    }

    func toggle(_ id: UUID) {
        runtime(for: id).phase.isRunning ? stop(id) : start(id)
    }

    func clearRequests(_ id: UUID) {
        runtime[id]?.requests = []
    }

    func copyURL(_ id: UUID) {
        guard let url = runtime(for: id).url else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(url.absoluteString, forType: .string)
        lastCopied = (id, .now)
    }

    func openURL(_ id: UUID) {
        guard let url = runtime(for: id).url else { return }
        NSWorkspace.shared.open(url)
    }

    // MARK: Engine events

    private func apply(_ event: EngineEvent) {
        switch event {
        case .tunnel(let tunnelID, let state, let at):
            guard let id = UUID(uuidString: tunnelID), tunnel(id) != nil else { return }
            var rt = runtime(for: id)
            switch state {
            case .connecting:
                // Each retry starts with "connecting"; keep showing the reconnect.
                if case .reconnecting = rt.phase {} else { rt.phase = .connecting }
            case .live(let url):
                rt.phase = .live
                rt.url = url
                rt.liveSince = at
                rt.lastError = nil
                if copyWhenReady.remove(id) != nil {
                    runtime[id] = rt
                    copyURL(id)
                }
            case .reconnecting(let error, let retryIn):
                rt.phase = .reconnecting(retryAt: at.addingTimeInterval(retryIn / .seconds(1)))
                rt.lastError = error
                rt.liveSince = nil
            case .failed(let error):
                rt.phase = .failed
                rt.lastError = error
                rt.liveSince = nil
                copyWhenReady.remove(id)
            case .stopped:
                rt.phase = .stopped
                rt.liveSince = nil
            }
            runtime[id] = rt

        case .requestStarted(let request):
            guard let id = UUID(uuidString: request.tunnel), tunnel(id) != nil else { return }
            var rt = runtime(for: id)
            nextRequestID += 1
            rt.totalRequests += 1
            rt.arrivals += 1
            rt.requests.insert(RequestRecord(id: nextRequestID, number: request.number, time: request.at,
                                             method: request.method.isEmpty ? "?" : request.method,
                                             path: request.path), at: 0)
            if rt.requests.count > Self.maxRequests { rt.requests.removeLast(rt.requests.count - Self.maxRequests) }
            runtime[id] = rt

        case .requestEnded(let request):
            guard let id = UUID(uuidString: request.tunnel), tunnel(id) != nil else { return }
            var rt = runtime(for: id)
            // Newest first, so this finds the current run's request with that number.
            if let i = rt.requests.firstIndex(where: { $0.number == request.number && !$0.isDone }) {
                rt.requests[i].status = request.status ?? 0
                rt.requests[i].elapsed = request.elapsed ?? .zero
            }
            rt.completions.append(request.status ?? 0)
            if rt.completions.count > 20 { rt.completions.removeFirst(rt.completions.count - 20) }
            runtime[id] = rt
        }
    }

    // MARK: Persistence

    /// In the app's sandbox container: ~/Library/Containers/eu.freakcloud.Coyote/Data/Library/Application Support/Coyote.
    private var fileURL: URL {
        let dir = URL.applicationSupportDirectory.appending(path: "Coyote", directoryHint: .isDirectory)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appending(path: "tunnels.json")
    }

    private func load() {
        guard let data = try? Data(contentsOf: fileURL) else { return }
        tunnels = (try? JSONDecoder().decode([SavedTunnel].self, from: data)) ?? []
    }

    private func save() {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        if let data = try? encoder.encode(tunnels) { try? data.write(to: fileURL, options: .atomic) }
    }
}

/// Checks a local address as it's typed, with the same rules as the engine.
func validateLocal(_ text: String) -> String? {
    let s = text.trimmingCharacters(in: .whitespaces)
    if s.isEmpty { return "Enter a port, such as 3000." }
    let port: Substring
    if let colon = s.lastIndex(of: ":") { port = s[s.index(after: colon)...] } else { port = Substring(s) }
    guard let n = Int(port), (1...65535).contains(n) else {
        return s.contains(":") ? "Use host:port, such as 192.168.1.20:8080." : "Ports are numbers from 1 to 65535."
    }
    return nil
}
