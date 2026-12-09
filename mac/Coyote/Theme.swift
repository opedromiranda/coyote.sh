//
//  Theme.swift
//  Coyote
//
//  "The Split": brand tokens, type and small shared pieces.
//

import SwiftUI

/// Brand tokens from the Coyote manual: plum #3F2D4E, teal #008FB0 and deep
/// teal #307A93. Teal (the accent) marks actions only; status has its own colours.
enum Brand {
    static let localHalf = Color("LocalHalf")
    static let publicHalf = Color("PublicHalf")
    static let plum = Color("Plum")
    static let plumInk = Color("PlumInk")
    static let ground = Color("Ground")
    static let live = Color("StatusLive")
    static let warn = Color("StatusWarn")
    static let error = Color("StatusError")
    /// Brand teal, for actions only. Set as the tint so it wins over the system accent.
    static let action = Color("AccentColor")

    /// The public domain tunnels live under, for placeholders before a tunnel is live.
    static let domain = "coyote.sh"
}

extension Font {
    /// Small label caps in SF Pro Expanded, standing in for the brand's Gamay Expanded.
    static func label(_ size: CGFloat = 10.5) -> Font {
        .system(size: size, weight: .semibold).width(.expanded)
    }

    static func address(_ size: CGFloat) -> Font {
        .system(size: size, weight: .medium, design: .monospaced)
    }
}

/// Expanded caps label, e.g. THIS MAC.
struct CapsLabel: View {
    let text: String
    var size: CGFloat = 10.5

    init(_ text: String, size: CGFloat = 10.5) {
        self.text = text
        self.size = size
    }

    var body: some View {
        Text(text.uppercased())
            .font(.label(size))
            .tracking(1.2)
    }
}

extension TunnelPhase {
    var color: Color {
        switch self {
        case .live: Brand.live
        case .connecting, .reconnecting: Brand.warn
        case .failed: Brand.error
        case .stopped: .secondary
        }
    }

    var title: String {
        switch self {
        case .live: "Live"
        case .connecting: "Connecting"
        case .reconnecting: "Reconnecting"
        case .failed: "Failed"
        case .stopped: "Stopped"
        }
    }
}

/// Colour for an HTTP status; 0 means the local app could not be reached.
func statusColor(_ status: Int) -> Color {
    switch status {
    case 200..<400: Brand.live
    case 400..<500: Brand.warn
    default: Brand.error
    }
}

struct StatusDot: View {
    let phase: TunnelPhase
    var size: CGFloat = 8

    var body: some View {
        Circle()
            .fill(phase == .stopped ? Color.secondary.opacity(0.45) : phase.color)
            .frame(width: size, height: size)
            .accessibilityLabel(phase.title)
    }
}

/// How a tunnel problem reads in the UI. The server's `message` is already
/// written for people; these add the short forms around it.
extension EngineError {
    /// For the seam capsule, next to the retry countdown.
    var short: String {
        switch code {
        case .subdomainTaken: "Subdomain in use"
        case .limitReached: "Tunnel limit"
        case .unauthorized: "Signing in"
        default: "Offline"
        }
    }

    /// The first line above the message when a tunnel failed.
    var headline: String {
        switch code {
        case .planRequired: "This needs Coyote Pro."
        case .limitReached: "Too many tunnels open."
        case .subdomainTaken: "That subdomain is in use."
        case .subdomainInvalid: "That subdomain can't be used."
        case .unauthorized, .invalidProof: "Coyote couldn't sign in."
        case .banned: "This account is suspended."
        case .clientOutdated: "This version of Coyote is too old."
        default: "The tunnel couldn't open."
        }
    }
}

/// "4m", "2h 5m": how long a tunnel has been live.
func uptime(since date: Date, now: Date) -> String {
    let s = max(0, Int(now.timeIntervalSince(date)))
    if s < 60 { return "just now" }
    let m = s / 60
    if m < 60 { return "\(m)m" }
    let h = m / 60
    return m % 60 == 0 ? "\(h)h" : "\(h)h \(m % 60)m"
}

func formatLatency(_ elapsed: Duration) -> String {
    let ms = Int64(elapsed / .milliseconds(1))
    if ms < 1 { return "<1 ms" }
    return ms < 1000 ? "\(ms) ms" : String(format: "%.1f s", Double(ms) / 1000)
}

/// A URL without its scheme: what people read and say aloud.
func displayHost(_ url: URL?) -> String {
    guard let url else { return "" }
    var s = url.absoluteString
    for scheme in ["https://", "http://"] where s.hasPrefix(scheme) {
        s.removeFirst(scheme.count)
    }
    return s.hasSuffix("/") ? String(s.dropLast()) : s
}
