//
//  TunnelDetail.swift
//  Coyote
//

import SwiftUI

struct TunnelDetail: View {
    @Environment(TunnelStore.self) private var store
    let tunnel: SavedTunnel
    @Binding var editing: SavedTunnel?

    private var rt: TunnelRuntime { store.runtime(for: tunnel.id) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            SplitHeader(tunnel: tunnel)
                .padding([.horizontal, .top], 20)
            evidence
                .padding(.horizontal, 22)
                .padding(.top, 30)
            requestsHeader
                .padding(.horizontal, 22)
                .padding(.top, 14)
                .padding(.bottom, 8)
            RequestTable(tunnel: tunnel)
        }
        .background(Brand.ground)
        .navigationTitle(tunnel.name)
        .navigationSubtitle(tunnel.portLabel)
        .toolbar {
            ToolbarItemGroup {
                Button {
                    store.toggle(tunnel.id)
                } label: {
                    Label(rt.phase.isRunning ? "Stop" : "Start",
                          systemImage: rt.phase.isRunning ? "stop.fill" : "play.fill")
                }
                .help(rt.phase.isRunning ? "Stop this tunnel" : "Start this tunnel")
                .keyboardShortcut("r", modifiers: .command)
                Button("Edit", systemImage: "slider.horizontal.3") { editing = tunnel }
                    .help("Edit port, subdomain and start-up")
            }
        }
    }

    /// Every status shows its evidence: what went wrong and what happens next.
    @ViewBuilder private var evidence: some View {
        if let error = rt.lastError, rt.phase != .live {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(systemName: rt.phase == .failed ? "xmark.octagon.fill" : "arrow.triangle.2.circlepath")
                    .foregroundStyle(rt.phase == .failed ? Brand.error : Brand.warn)
                VStack(alignment: .leading, spacing: 2) {
                    Text(rt.phase == .failed ? error.headline : error.message)
                        .font(.callout.weight(.medium))
                    Text(rt.phase == .failed ? error.message : "Coyote keeps retrying on its own; the URL comes back when it reconnects.")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                Spacer()
                if rt.phase == .failed {
                    Button("Try Again") { store.start(tunnel.id) }
                }
            }
        } else if tunnel.subdomain.isEmpty, rt.phase == .live {
            Text("This URL is random and changes each time the tunnel starts. Reserve a subdomain to keep one.")
                .font(.callout)
                .foregroundStyle(.secondary)
        }
    }

    private var requestsHeader: some View {
        HStack(alignment: .firstTextBaseline) {
            CapsLabel("Requests")
                .foregroundStyle(Brand.plumInk)
            if rt.totalRequests > 0 {
                Text("\(rt.totalRequests) since start")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
            Spacer()
            Text("Kept on this Mac only")
                .font(.caption)
                .foregroundStyle(.secondary)
            Button("Clear") { store.clearRequests(tunnel.id) }
                .controlSize(.small)
                .disabled(rt.requests.isEmpty)
        }
    }
}

struct RequestTable: View {
    @Environment(TunnelStore.self) private var store
    let tunnel: SavedTunnel
    @State private var selection: RequestRecord.ID?

    private static let timeFormat = Date.VerbatimFormatStyle(
        format: "\(hour: .twoDigits(clock: .twentyFourHour, hourCycle: .zeroBased)):\(minute: .twoDigits):\(second: .twoDigits)",
        timeZone: .current, calendar: .current)

    var body: some View {
        let rt = store.runtime(for: tunnel.id)
        if rt.requests.isEmpty {
            empty(rt)
        } else {
            Table(rt.requests, selection: $selection) {
                TableColumn("Time") { r in
                    Text(r.time, format: Self.timeFormat)
                        .font(.body.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
                .width(min: 70, ideal: 78, max: 90)
                TableColumn("Method") { r in
                    Text(r.method)
                        .font(.system(.body, design: .monospaced).weight(.semibold))
                        .foregroundStyle(Brand.plumInk)
                }
                .width(min: 56, ideal: 66, max: 84)
                TableColumn("Path") { r in
                    Text(r.path)
                        .font(.system(.body, design: .monospaced))
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .help(r.path)
                }
                TableColumn("Status") { r in
                    statusCell(r)
                }
                .width(min: 60, ideal: 80, max: 110)
                TableColumn("Latency") { r in
                    if let elapsed = r.elapsed {
                        Text(formatLatency(elapsed))
                            .font(.body.monospacedDigit())
                            .foregroundStyle(elapsed >= .seconds(1) ? Brand.warn : .primary)
                    } else {
                        Text("…").foregroundStyle(.tertiary)
                    }
                }
                .width(min: 64, ideal: 76, max: 96)
            }
            .contextMenu(forSelectionType: RequestRecord.ID.self) { ids in
                if let id = ids.first, let r = rt.requests.first(where: { $0.id == id }) {
                    Button("Copy Path") { copy(r.path) }
                    if let base = rt.url {
                        Button("Copy Full URL") { copy(base.absoluteString.trimmingSuffix("/") + r.path) }
                    }
                }
            }
        }
    }

    @ViewBuilder private func statusCell(_ r: RequestRecord) -> some View {
        switch r.status {
        case nil:
            Text("…").foregroundStyle(.tertiary).accessibilityLabel("In progress")
        case 0?:
            Text("No reply")
                .foregroundStyle(Brand.error)
                .help("Nothing answered on \(tunnel.localDisplay). Is your app running?")
        case let code?:
            Text(String(code))
                .font(.body.monospacedDigit().weight(.semibold))
                .foregroundStyle(statusColor(code))
        }
    }

    @ViewBuilder private func empty(_ rt: TunnelRuntime) -> some View {
        VStack(spacing: 8) {
            Spacer()
            if rt.phase == .live {
                Text("Waiting for the first request")
                    .font(.headline)
                Text("Open the URL or point a webhook at it. Each request appears here with its status and latency.")
                    .multilineTextAlignment(.center)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: 360)
            } else {
                Text("No requests yet")
                    .font(.headline)
                Text("Start the tunnel and the requests it receives are listed here.")
                    .multilineTextAlignment(.center)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: 360)
            }
            Spacer()
        }
        .frame(maxWidth: .infinity)
    }

    private func copy(_ s: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(s, forType: .string)
    }
}

private extension String {
    func trimmingSuffix(_ suffix: String) -> String {
        hasSuffix(suffix) ? String(dropLast(suffix.count)) : self
    }
}
