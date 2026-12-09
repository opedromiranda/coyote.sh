//
//  SplitHeader.swift
//  Coyote
//

import SwiftUI

/// The signature: the app icon's vertical cut used as a tunnel's header. This
/// Mac on the deep-teal half, the internet on the light half, and the tunnel's
/// state on the seam between them. Requests cross the seam as pulses.
struct SplitHeader: View {
    @Environment(TunnelStore.self) private var store
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let tunnel: SavedTunnel

    private var rt: TunnelRuntime { store.runtime(for: tunnel.id) }
    private var parted: Bool { rt.phase != .live }

    var body: some View {
        HStack(spacing: parted ? 10 : 0) {
            localHalf
            publicHalf
        }
        .frame(height: 176)
        .overlay { SeamPulses(arrivals: rt.arrivals, completions: rt.completions, enabled: !reduceMotion) }
        .overlay(alignment: .bottom) { SeamCapsule(tunnel: tunnel, reduceMotion: reduceMotion).offset(y: 15) }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: parted)
    }

    private var localHalf: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(tunnel.localDisplay)
                .font(.address(26))
                .foregroundStyle(.white)
                .lineLimit(1)
                .minimumScaleFactor(0.6)
                .textSelection(.enabled)
            Text(rt.phase == .live ? "On this Mac · requests are forwarded here" : "On this Mac · your app's port")
                .font(.callout)
                .foregroundStyle(.white.opacity(0.88))
            // Same height as the public half's action row, so both addresses share a line.
            TimelineView(.periodic(from: .now, by: 1)) { context in
                Text(trafficLine(now: context.date))
                    .font(.callout.monospacedDigit())
                    .foregroundStyle(.white.opacity(0.88))
            }
            .frame(height: 28, alignment: .leading)
        }
        .padding(.leading, 24)
        .padding(.trailing, 44)
        .padding(.vertical, 20)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
        .background(Brand.localHalf, in: UnevenRoundedRectangle(topLeadingRadius: 14, bottomLeadingRadius: 14, bottomTrailingRadius: parted ? 6 : 0, topTrailingRadius: parted ? 6 : 0))
        .accessibilityElement(children: .combine)
    }

    private var publicHalf: some View {
        VStack(alignment: .leading, spacing: 10) {
            Group {
                if let url = rt.url {
                    Text(displayHost(url))
                        .foregroundStyle(Brand.plumInk.opacity(rt.phase == .live ? 1 : 0.45))
                        .textSelection(.enabled)
                } else {
                    Text(placeholderHost)
                        .foregroundStyle(Brand.plumInk.opacity(0.6))
                }
            }
            .font(.address(26))
            .lineLimit(1)
            .truncationMode(.middle)
            .minimumScaleFactor(0.6)
            Text(rt.phase == .live ? "On the internet · share this address" : "On the internet · reachable once live")
                .font(.callout)
                .foregroundStyle(.secondary)
            actions
        }
        .padding(.leading, 44)
        .padding(.trailing, 24)
        .padding(.vertical, 20)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
        .background(Brand.publicHalf, in: UnevenRoundedRectangle(topLeadingRadius: parted ? 6 : 0, bottomLeadingRadius: parted ? 6 : 0, bottomTrailingRadius: 14, topTrailingRadius: 14))
        .overlay {
            UnevenRoundedRectangle(topLeadingRadius: parted ? 6 : 0, bottomLeadingRadius: parted ? 6 : 0, bottomTrailingRadius: 14, topTrailingRadius: 14)
                .strokeBorder(Color.primary.opacity(0.08))
        }
    }

    private func trafficLine(now: Date) -> String {
        guard rt.totalRequests > 0, let last = rt.requests.first?.time else { return "No requests yet" }
        let ago = max(0, Int(now.timeIntervalSince(last)))
        let when = ago < 60 ? "\(ago)s ago" : "\(ago / 60)m ago"
        return "\(rt.totalRequests) request\(rt.totalRequests == 1 ? "" : "s") · last \(when)"
    }

    private var placeholderHost: String {
        "\(tunnel.subdomain.isEmpty ? "random" : tunnel.subdomain).\(Brand.domain)"
    }

    @ViewBuilder private var actions: some View {
        HStack(spacing: 8) {
            if rt.phase == .live {
                Button {
                    store.copyURL(tunnel.id)
                } label: {
                    Label(justCopied ? "Copied" : "Copy URL", systemImage: justCopied ? "checkmark" : "doc.on.doc")
                }
                .buttonStyle(.borderedProminent)
                .keyboardShortcut("c", modifiers: [.command, .shift])
                Button("Open", systemImage: "arrow.up.forward.app") { store.openURL(tunnel.id) }
                    .buttonStyle(.bordered)
            } else if rt.phase.isRunning {
                Button("Stop", systemImage: "stop.fill") { store.stop(tunnel.id) }
                    .buttonStyle(.bordered)
            } else {
                Button("Start Tunnel", systemImage: "play.fill") { store.start(tunnel.id) }
                    .buttonStyle(.borderedProminent)
            }
        }
        .controlSize(.regular)
        .frame(height: 28)
    }

    private var justCopied: Bool {
        guard let c = store.lastCopied, c.id == tunnel.id else { return false }
        return Date.now.timeIntervalSince(c.at) < 2
    }
}

/// The tunnel's state, hanging from the cut.
struct SeamCapsule: View {
    @Environment(TunnelStore.self) private var store
    let tunnel: SavedTunnel
    var reduceMotion = false
    /// With Reduce Motion, each finished request flashes the capsule instead of a pulse.
    @State private var flash: Color?

    var body: some View {
        let rt = store.runtime(for: tunnel.id)
        TimelineView(.periodic(from: .now, by: 1)) { context in
            HStack(spacing: 6) {
                if rt.phase == .connecting {
                    ProgressView().controlSize(.mini).tint(.white)
                } else {
                    StatusDot(phase: rt.phase, size: 7)
                }
                Text(text(rt, now: context.date))
                    .font(.system(size: 12, weight: .semibold))
                    .monospacedDigit()
            }
            .foregroundStyle(.white)
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .background(Brand.plum, in: Capsule())
            .overlay(Capsule().fill((flash ?? .clear).opacity(0.55)))
            .overlay(Capsule().strokeBorder(.white, lineWidth: 2.5))
            .shadow(color: .black.opacity(0.18), radius: 4, y: 2)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Tunnel status")
        .onChange(of: rt.completions) { _, new in
            guard reduceMotion else { return }
            flash = statusColor(new.last ?? 200)
            Task {
                try? await Task.sleep(for: .milliseconds(300))
                flash = nil
            }
        }
    }

    private func text(_ rt: TunnelRuntime, now: Date) -> String {
        switch rt.phase {
        case .live:
            "Live · \(uptime(since: rt.liveSince ?? now, now: now))"
        case .connecting:
            "Connecting…"
        case .reconnecting(let retryAt):
            if let retryAt, retryAt > now {
                "\(rt.lastError?.short ?? "Offline") · \(Int(retryAt.timeIntervalSince(now).rounded(.up)))s"
            } else {
                "\(rt.lastError?.short ?? "Offline") · retrying"
            }
        case .failed: "Failed"
        case .stopped: "Stopped"
        }
    }
}

/// Requests crossing the seam: in from the internet, back out tinted by status.
private struct SeamPulses: View {
    let arrivals: Int
    let completions: [Int]
    let enabled: Bool

    private struct Pulse: Identifiable {
        let id = UUID()
        let inbound: Bool
        let color: Color
        let start: Date
    }

    @State private var pulses: [Pulse] = []
    private static let duration: TimeInterval = 0.5
    private static let reach: CGFloat = 90

    var body: some View {
        TimelineView(.animation(paused: pulses.isEmpty)) { context in
            Canvas { gc, size in
                let mid = CGPoint(x: size.width / 2, y: size.height / 2)
                for p in pulses {
                    let t = min(1, context.date.timeIntervalSince(p.start) / Self.duration)
                    let eased = 1 - pow(1 - t, 3)
                    let dir: CGFloat = p.inbound ? -1 : 1
                    let x = mid.x - dir * Self.reach + dir * 2 * Self.reach * eased
                    let alpha = t < 0.8 ? 1 : (1 - t) / 0.2
                    let trail = Path(roundedRect: CGRect(x: dir > 0 ? x - 26 : x, y: mid.y - 2, width: 26, height: 4), cornerRadius: 2)
                    gc.fill(trail, with: .color(p.color.opacity(0.35 * alpha)))
                    gc.fill(Path(ellipseIn: CGRect(x: x - 4, y: mid.y - 4, width: 8, height: 8)), with: .color(p.color.opacity(alpha)))
                }
            }
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        .onChange(of: arrivals) { add(inbound: true, color: Color(red: 0.75, green: 0.68, blue: 0.82)) }
        .onChange(of: completions) { _, new in add(inbound: false, color: statusColor(new.last ?? 200)) }
    }

    private func add(inbound: Bool, color: Color) {
        guard enabled else { return }
        let now = Date.now
        pulses.removeAll { now.timeIntervalSince($0.start) > Self.duration }
        if pulses.count < 12 { pulses.append(Pulse(inbound: inbound, color: color, start: now)) }
        Task {
            try? await Task.sleep(for: .seconds(Self.duration + 0.05))
            pulses.removeAll { Date.now.timeIntervalSince($0.start) > Self.duration }
        }
    }
}
