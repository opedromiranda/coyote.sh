//
//  EngineTests.swift
//  CoyoteTests
//

import Foundation
import Testing
@testable import Coyote

/// Engine tests share the one engine libcoyote allows, so they run one at a time.
@Suite(.serialized)
struct EngineTests {
    @Test func protocolVersion() {
        #expect(Engine.protocolVersion == 2)
    }

    @Test func normalizeLocal() throws {
        #expect(try Engine.normalizeLocal("3000") == "127.0.0.1:3000")
        #expect(try Engine.normalizeLocal("http://localhost:5173/") == "localhost:5173")

        let error = #expect(throws: EngineError.self) { try Engine.normalizeLocal("junk") }
        #expect(error?.code == .invalidRequest)
        #expect(error?.message.isEmpty == false)
    }

    @Test func decodesReplies() throws {
        let reply = Data(#"""
        {"reservations":[{"subdomain":"myapp","created_at":"2026-12-09T18:54:03.466482+01:00"}],"allowance":3}
        """#.utf8)
        let list: Reservations = try Engine.decodeReply(reply)
        #expect(list.allowance == 3)
        #expect(list.reservations.first?.subdomain == "myapp")
        // 17:54:03.466 UTC on 2026-12-09
        let created = try #require(list.reservations.first?.createdAt.timeIntervalSince1970)
        #expect(abs(created - 1_796_838_843.466) < 0.001)

        let refusal = Data(#"{"error":{"code":"plan_required","message":"Custom subdomains are part of Coyote Pro."}}"#.utf8)
        #expect(throws: EngineError(code: .planRequired, message: "Custom subdomains are part of Coyote Pro.")) {
            let _: Reservations = try Engine.decodeReply(refusal)
        }

        let garbage = Data(#"{"reservations":"nope"}"#.utf8)
        let error = #expect(throws: EngineError.self) {
            let _: Reservations = try Engine.decodeReply(garbage)
        }
        #expect(error?.code == .unavailable)
    }

    @Test func decodesEvents() throws {
        func event(_ json: String) throws -> EngineEvent? {
            try Engine.makeDecoder().decode(WireEvent.self, from: Data(json.utf8)).event
        }
        let at = #""at":"2026-12-09T18:54:03Z""#
        let when = Date(timeIntervalSince1970: 1_796_842_443)

        #expect(try event(#"{"type":"status","tunnel":"t1","status":"live","url":"https://a.coyote.sh",\#(at)}"#)
                == .tunnel(id: "t1", .live(url: URL(string: "https://a.coyote.sh")!), at: when))
        #expect(try event(#"{"type":"status","tunnel":"t1","status":"reconnecting","error":{"code":"unavailable","message":"x"},"retry_ms":1500,\#(at)}"#)
                == .tunnel(id: "t1", .reconnecting(.unavailable("x"), retryIn: .milliseconds(1500)), at: when))
        #expect(try event(#"{"type":"request_start","tunnel":"t1","request":7,"method":"GET","path":"/a?b=1",\#(at)}"#)
                == .requestStarted(TunnelRequest(tunnel: "t1", number: 7, method: "GET", path: "/a?b=1", at: when)))
        // No http_status: the local app didn't answer.
        #expect(try event(#"{"type":"request_end","tunnel":"t1","request":7,"method":"GET","path":"/","elapsed_ms":12,\#(at)}"#)
                == .requestEnded(TunnelRequest(tunnel: "t1", number: 7, method: "GET", path: "/", status: nil, elapsed: .milliseconds(12), at: when)))
        // Kinds a newer engine might send are skipped.
        #expect(try event(#"{"type":"something_new","tunnel":"t1",\#(at)}"#) == nil)
        #expect(try event(#"{"type":"status","tunnel":"t1","status":"something_new",\#(at)}"#) == nil)
    }

    /// The real engine against a server that isn't there: calls fail cleanly,
    /// and a tunnel started before signing in says why it can't open.
    @Test(.timeLimit(.minutes(1)))
    func withoutServer() async throws {
        let engine = Engine(server: URL(string: "http://127.0.0.1:1")!, client: "CoyoteTests")

        let error = await #expect(throws: EngineError.self) {
            try await engine.startSession(appTransaction: "jws", transactions: [])
        }
        #expect(error?.code == .unavailable)

        let refused = await #expect(throws: EngineError.self) {
            try await engine.startTunnel(id: "t1", local: "not a port")
        }
        #expect(refused?.code == .invalidRequest)

        try await engine.startTunnel(id: "t1", local: "3000")
        var states: [TunnelState] = []
        for await event in engine.events {
            if case .tunnel("t1", let state, _) = event {
                states.append(state)
                if case .failed = state { break }
            }
        }
        #expect(states == [.connecting, .failed(EngineError(code: .unauthorized, message: "Not signed in yet."))])

        await engine.shutdown()
        await engine.shutdown()  // twice is harmless

        // With the first one shut down, a new engine can start.
        let again = Engine(server: URL(string: "http://127.0.0.1:1")!, client: "CoyoteTests")
        await again.shutdown()
    }
}
