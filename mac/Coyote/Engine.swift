//
//  Engine.swift
//  Coyote
//
//  Swift face of the Go tunnel engine (engine/cmd/libcoyote). The C calls
//  block, so every call that may touch the network runs on a background
//  queue and is async here; events come in on a Go thread and are handed
//  out through `events`, an AsyncStream to iterate from the main actor.
//

import Foundation
import Synchronization

// MARK: - Types

/// An error from the engine or the server. `message` is written for people
/// and can be shown as is.
nonisolated struct EngineError: LocalizedError, Codable, Sendable, Equatable {
    var code: Code
    var message: String

    var errorDescription: String? { message }

    /// The server's error codes. Open-ended, so a newer server's codes decode too.
    struct Code: RawRepresentable, Codable, Hashable, Sendable {
        var rawValue: String

        static let invalidRequest = Code(rawValue: "invalid_request")
        static let unauthorized = Code(rawValue: "unauthorized")
        static let invalidProof = Code(rawValue: "invalid_proof")
        static let banned = Code(rawValue: "banned")
        static let clientOutdated = Code(rawValue: "client_outdated")
        static let planRequired = Code(rawValue: "plan_required")
        static let limitReached = Code(rawValue: "limit_reached")
        static let subdomainTaken = Code(rawValue: "subdomain_taken")
        static let subdomainInvalid = Code(rawValue: "subdomain_invalid")
        static let unavailable = Code(rawValue: "unavailable")
    }

    static func unavailable(_ message: String) -> EngineError {
        EngineError(code: .unavailable, message: message)
    }
}

nonisolated struct Account: Codable, Sendable, Equatable {
    enum Plan: String, Codable, Sendable {
        case free, pro
    }

    struct Limits: Codable, Sendable, Equatable {
        var tunnels: Int       // open at the same time
        var reservations: Int  // reserved subdomains allowed now
    }

    var plan: Plan
    var limits: Limits
    var proUntil: Date?
}

nonisolated struct Reservation: Codable, Sendable, Equatable, Identifiable {
    var subdomain: String
    var createdAt: Date

    var id: String { subdomain }
}

nonisolated struct Reservations: Codable, Sendable, Equatable {
    var reservations: [Reservation]
    var allowance: Int  // how many this account may hold
}

/// Where a tunnel is in its life.
nonisolated enum TunnelState: Sendable, Equatable {
    case connecting
    case live(url: URL)
    /// Lost or refused for now; the engine tries again after `retryIn`.
    case reconnecting(EngineError, retryIn: Duration)
    /// The engine gave up; the error says why.
    case failed(EngineError)
    /// Stopped on request.
    case stopped
}

/// One visitor request through a tunnel. Started requests have no status yet.
nonisolated struct TunnelRequest: Sendable, Equatable, Identifiable {
    var tunnel: String
    var number: Int64          // counts up per tunnel run
    var method: String
    var path: String
    var status: Int?           // nil until it ends, and if the local app didn't answer
    var elapsed: Duration?     // set when it ends
    var at: Date

    var id: String { "\(tunnel)#\(number)" }
}

nonisolated enum EngineEvent: Sendable, Equatable {
    case tunnel(id: String, TunnelState, at: Date)
    case requestStarted(TunnelRequest)
    case requestEnded(TunnelRequest)
}

// MARK: - Engine

/// The tunnel engine. The Go side keeps a single engine per process, so only
/// one `Engine` may exist at a time; call `shutdown()` before making another.
nonisolated final class Engine: Sendable {
    let events: AsyncStream<EngineEvent>

    private let sink: Unmanaged<EventSink>
    private let isShutDown = Atomic<Bool>(false)
    private static let exists = Atomic<Bool>(false)

    /// The protocol version the engine speaks.
    static var protocolVersion: Int { Int(CoyoteProtocolVersion()) }

    /// - Parameters:
    ///   - server: Coyote's API, e.g. https://api.coyote.sh.
    ///   - client: sent to the server for its logs.
    init(server: URL, client: String = Engine.defaultClient) {
        let created = Engine.exists.compareExchange(expected: false, desired: true, ordering: .sequentiallyConsistent)
        precondition(created.exchanged, "only one Engine may exist at a time; shut down the other first")

        let (stream, continuation) = AsyncStream.makeStream(of: EngineEvent.self, bufferingPolicy: .unbounded)
        events = stream
        sink = Unmanaged.passRetained(EventSink(continuation))

        withCStrings(server.absoluteString, client) { server, client in
            CoyoteStart(server, client, { ctx, json in
                guard let ctx, let json else { return }
                Unmanaged<EventSink>.fromOpaque(ctx).takeUnretainedValue().receive(json)
            }, sink.toOpaque())
        }
    }

    /// Stops every tunnel and the engine, then ends `events`. Safe to call twice.
    func shutdown() async {
        guard !isShutDown.exchange(true, ordering: .sequentiallyConsistent) else { return }
        await onBackground {
            CoyoteStop()  // returns once the last event was delivered
        }
        sink.takeUnretainedValue().continuation.finish()
        sink.release()
        Engine.exists.store(false, ordering: .sequentiallyConsistent)
    }

    // MARK: Account

    /// Signs in with the App Store records: the JWS of `AppTransaction.shared`
    /// and of each `Transaction.currentEntitlements`. Call it at launch and
    /// whenever StoreKit reports a change. The engine renews the session by
    /// itself from these records afterwards.
    func startSession(appTransaction: String, transactions: [String]) async throws -> Account {
        let txs = String(decoding: try JSONEncoder().encode(transactions), as: UTF8.self)
        let reply: AccountReply = try await call {
            withCStrings(appTransaction, txs) { CoyoteStartSession($0, $1) }
        }
        return reply.account
    }

    func reservations() async throws -> Reservations {
        try await call { CoyoteReservations() }
    }

    func reserve(_ subdomain: String) async throws -> Reservation {
        let reply: ReservationReply = try await call {
            withCStrings(subdomain) { CoyoteReserve($0) }
        }
        return reply.reservation
    }

    func release(_ subdomain: String) async throws {
        let _: Empty = try await call {
            withCStrings(subdomain) { CoyoteRelease($0) }
        }
    }

    // MARK: Tunnels

    /// Opens a tunnel to `local` and keeps it open until `stopTunnel(id)`.
    /// `id` is the app's own name for it; starting an id that is running
    /// restarts it. `subdomain` is a reserved name, or nil for a random one.
    /// Progress arrives as `.tunnel` events; this throws only for a bad address.
    func startTunnel(id: String, local: String, subdomain: String? = nil) async throws {
        let _: Empty = try await call {
            withCStrings(id, local, subdomain ?? "") { CoyoteStartTunnel($0, $1, $2) }
        }
    }

    /// Closes a tunnel and waits for it to finish. Unknown ids are ignored.
    func stopTunnel(id: String) async {
        await onBackground {
            withCStrings(id) { CoyoteStopTunnel($0) }
        }
    }

    func stopAllTunnels() async {
        await onBackground { CoyoteStopAll() }
    }

    // MARK: Helpers

    /// Turns what a user types for a local address ("3000", "localhost:3000",
    /// "http://localhost:3000/") into host:port, or explains what's wrong.
    static func normalizeLocal(_ local: String) throws(EngineError) -> String {
        let reply: AddressReply = try decodeReply(withCStrings(local) { CoyoteNormalizeLocal($0) })
        return reply.address
    }

    static var defaultClient: String {
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "dev"
        let os = ProcessInfo.processInfo.operatingSystemVersion
        return "Coyote/\(version) (macOS \(os.majorVersion).\(os.minorVersion).\(os.patchVersion))"
    }

    private func call<T: Decodable & Sendable>(_ fn: @escaping @Sendable () -> UnsafeMutablePointer<CChar>?) async throws(EngineError) -> T {
        let result: Result<T, EngineError> = await onBackground {
            Result { () throws(EngineError) in try Engine.decodeReply(fn()) }
        }
        return try result.get()
    }
}

// MARK: - Replies

private nonisolated struct ErrorReply: Decodable { var error: EngineError? }
private nonisolated struct AccountReply: Decodable, Sendable { var account: Account }
private nonisolated struct ReservationReply: Decodable, Sendable { var reservation: Reservation }
private nonisolated struct AddressReply: Decodable, Sendable { var address: String }
private nonisolated struct Empty: Decodable, Sendable {}

nonisolated extension Engine {
    /// Reads a reply from libcoyote and frees it: the value, or the error it carries.
    static func decodeReply<T: Decodable>(_ reply: UnsafeMutablePointer<CChar>?) throws(EngineError) -> T {
        guard let reply else { throw .unavailable("The tunnel engine didn't answer.") }
        defer { CoyoteFree(reply) }
        return try decodeReply(Data(bytes: reply, count: strlen(reply)))
    }

    static func decodeReply<T: Decodable>(_ data: Data) throws(EngineError) -> T {
        let decoder = makeDecoder()
        if let error = try? decoder.decode(ErrorReply.self, from: data).error {
            throw error
        }
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw .unavailable("The tunnel engine sent something this version of Coyote doesn't understand.")
        }
    }

    /// Decodes the engine's JSON: snake_case keys and Go's RFC 3339 times.
    static func makeDecoder() -> JSONDecoder {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        decoder.dateDecodingStrategy = .custom { decoder in
            let text = try decoder.singleValueContainer().decode(String.self)
            if let date = (try? Date(text, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
                ?? (try? Date(text, strategy: Date.ISO8601FormatStyle())) {
                return date
            }
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "not an RFC 3339 time: \(text)"))
        }
        return decoder
    }
}

// MARK: - Events

/// Receives events from Go. Lives from `init` to `shutdown`, kept alive by
/// the Unmanaged reference the C callback carries.
private nonisolated final class EventSink: Sendable {
    let continuation: AsyncStream<EngineEvent>.Continuation

    init(_ continuation: AsyncStream<EngineEvent>.Continuation) {
        self.continuation = continuation
    }

    func receive(_ json: UnsafePointer<CChar>) {
        let data = Data(bytes: json, count: strlen(json))
        guard let wire = try? Engine.makeDecoder().decode(WireEvent.self, from: data),
              let event = wire.event else { return }  // unknown kinds are for newer apps
        continuation.yield(event)
    }
}

/// An event as libcoyote encodes it (engine/event.go).
nonisolated struct WireEvent: Decodable {
    var type: String
    var tunnel: String
    var status: String?
    var url: String?
    var error: EngineError?
    var retryMs: Int64?
    var request: Int64?
    var method: String?
    var path: String?
    var httpStatus: Int?
    var elapsedMs: Int64?
    var at: Date

    var event: EngineEvent? {
        switch type {
        case "status":
            guard let state else { return nil }
            return .tunnel(id: tunnel, state, at: at)
        case "request_start":
            return .requestStarted(tunnelRequest)
        case "request_end":
            var r = tunnelRequest
            r.status = httpStatus
            r.elapsed = .milliseconds(elapsedMs ?? 0)
            return .requestEnded(r)
        default:
            return nil
        }
    }

    private var state: TunnelState? {
        let problem = error ?? .unavailable("Something went wrong.")
        switch status {
        case "connecting": return .connecting
        case "live": return url.flatMap(URL.init(string:)).map { .live(url: $0) }
        case "reconnecting": return .reconnecting(problem, retryIn: .milliseconds(retryMs ?? 0))
        case "failed": return .failed(problem)
        case "stopped": return .stopped
        default: return nil
        }
    }

    private var tunnelRequest: TunnelRequest {
        TunnelRequest(tunnel: tunnel, number: request ?? 0, method: method ?? "", path: path ?? "", at: at)
    }
}

// MARK: - C plumbing

/// Runs blocking work on a background queue, off Swift's cooperative threads.
private nonisolated func onBackground<T: Sendable>(_ work: @escaping @Sendable () -> T) async -> T {
    await withCheckedContinuation { continuation in
        DispatchQueue.global(qos: .userInitiated).async {
            continuation.resume(returning: work())
        }
    }
}

// libcoyote takes `char *` (Go doesn't write to them), so Swift strings need
// an explicit mutable pointer.
private nonisolated func withCStrings<R>(_ a: String, _ body: (UnsafeMutablePointer<CChar>) -> R) -> R {
    a.withCString { a in body(UnsafeMutablePointer(mutating: a)) }
}

private nonisolated func withCStrings<R>(_ a: String, _ b: String, _ body: (UnsafeMutablePointer<CChar>, UnsafeMutablePointer<CChar>) -> R) -> R {
    a.withCString { a in
        b.withCString { b in body(UnsafeMutablePointer(mutating: a), UnsafeMutablePointer(mutating: b)) }
    }
}

private nonisolated func withCStrings<R>(_ a: String, _ b: String, _ c: String,
                                         _ body: (UnsafeMutablePointer<CChar>, UnsafeMutablePointer<CChar>, UnsafeMutablePointer<CChar>) -> R) -> R {
    a.withCString { a in
        b.withCString { b in
            c.withCString { c in
                body(UnsafeMutablePointer(mutating: a), UnsafeMutablePointer(mutating: b), UnsafeMutablePointer(mutating: c))
            }
        }
    }
}
