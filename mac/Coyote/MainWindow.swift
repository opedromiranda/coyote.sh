//
//  MainWindow.swift
//  Coyote
//

import SwiftUI

struct MainWindow: View {
    @Environment(TunnelStore.self) private var store
    @State private var selection: UUID?
    @State private var editing: SavedTunnel?
    @State private var creating = false

    var body: some View {
        NavigationSplitView {
            Sidebar(selection: $selection, editing: $editing, creating: $creating)
                .navigationSplitViewColumnWidth(min: 200, ideal: 230, max: 300)
        } detail: {
            if let id = selection, let tunnel = store.tunnel(id) {
                TunnelDetail(tunnel: tunnel, editing: $editing)
                    .id(id)
            } else {
                Welcome(creating: $creating)
            }
        }
        .frame(minWidth: 760, minHeight: 480)
        .sheet(isPresented: $creating) {
            TunnelEditor(tunnel: nil) { selection = $0 }
        }
        .sheet(item: $editing) { tunnel in
            TunnelEditor(tunnel: tunnel) { _ in }
        }
        .alert("Couldn't start the tunnel", isPresented: startErrorShown, presenting: store.startError) { _ in
            Button("OK") {}
        } message: { error in
            Text(error.message)
        }
        .onAppear {
            if selection == nil { selection = store.running.first?.id ?? store.tunnels.first?.id }
        }
        .onReceive(NotificationCenter.default.publisher(for: .coyoteSelectTunnel)) { note in
            if let id = note.object as? UUID { selection = id }
        }
        .onReceive(NotificationCenter.default.publisher(for: .coyoteNewTunnel)) { _ in creating = true }
    }

    private var startErrorShown: Binding<Bool> {
        Binding(get: { store.startError != nil }, set: { if !$0 { store.startError = nil } })
    }
}

extension Notification.Name {
    static let coyoteSelectTunnel = Notification.Name("coyoteSelectTunnel")
    static let coyoteNewTunnel = Notification.Name("coyoteNewTunnel")
}

struct Sidebar: View {
    @Environment(TunnelStore.self) private var store
    @Binding var selection: UUID?
    @Binding var editing: SavedTunnel?
    @Binding var creating: Bool
    @State private var pendingDelete: SavedTunnel?

    private var deleteShown: Binding<Bool> {
        Binding(get: { pendingDelete != nil }, set: { if !$0 { pendingDelete = nil } })
    }

    var body: some View {
        List(selection: $selection) {
            if !store.running.isEmpty {
                Section("Running") {
                    ForEach(store.running) { row($0) }
                }
            }
            if !store.idle.isEmpty {
                Section(store.running.isEmpty ? "Tunnels" : "Saved") {
                    ForEach(store.idle) { row($0) }
                }
            }
        }
        .listStyle(.sidebar)
        .onDeleteCommand {
            if let id = selection { pendingDelete = store.tunnel(id) }
        }
        .confirmationDialog("Delete this tunnel?", isPresented: deleteShown, presenting: pendingDelete) { tunnel in
            Button("Delete \(tunnel.name)", role: .destructive) {
                if selection == tunnel.id { selection = nil }
                store.delete(tunnel.id)
            }
        } message: { _ in
            Text("It stops if it is running and is removed from your saved tunnels.")
        }
        .overlay {
            if store.tunnels.isEmpty {
                ContentUnavailableView {
                    Label("No tunnels", systemImage: "point.3.connected.trianglepath.dotted")
                } description: {
                    Text("Add one to give a local port a public URL.")
                }
            }
        }
        .safeAreaInset(edge: .bottom) {
            HStack {
                Button {
                    creating = true
                } label: {
                    Label("New Tunnel", systemImage: "plus")
                }
                .buttonStyle(.borderless)
                Spacer()
                PlanBadge()
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
        }
    }

    /// Under the name: where it is reachable when live, otherwise its state.
    private func subtitle(_ tunnel: SavedTunnel, _ rt: TunnelRuntime) -> String {
        switch rt.phase {
        case .live: displayHost(rt.url)
        case .stopped: tunnel.startAtLaunch ? "Starts with Coyote" : "Stopped"
        default: rt.phase.title
        }
    }

    private func row(_ tunnel: SavedTunnel) -> some View {
        let rt = store.runtime(for: tunnel.id)
        return HStack(spacing: 9) {
            StatusDot(phase: rt.phase)
            VStack(alignment: .leading, spacing: 1) {
                Text(tunnel.name)
                    .lineLimit(1)
                Text(subtitle(tunnel, rt))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 4)
            Text(tunnel.portLabel)
                .font(.system(.caption, design: .monospaced))
                .foregroundStyle(.secondary)
        }
        .padding(.vertical, 2)
        .tag(tunnel.id)
        .contextMenu {
            Button(rt.phase.isRunning ? "Stop" : "Start") { store.toggle(tunnel.id) }
            Button("Copy URL") { store.copyURL(tunnel.id) }
                .disabled(rt.url == nil || rt.phase != .live)
            Divider()
            Button("Edit…") { editing = tunnel }
            Button("Delete…", role: .destructive) { pendingDelete = tunnel }
        }
    }
}

/// The plan, bottom right of the sidebar; opens Settings.
private struct PlanBadge: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        SettingsLink {
            Group {
                if model.isPro {
                    Label("Pro", systemImage: "checkmark.seal.fill")
                } else if model.account != nil {
                    Label("Free", systemImage: "person.crop.circle")
                } else if model.problem != nil {
                    Label("Can't connect", systemImage: "exclamationmark.triangle")
                } else {
                    Label("Connecting…", systemImage: "person.crop.circle")
                }
            }
            .font(.caption)
        }
        .buttonStyle(.borderless)
        .foregroundStyle(model.problem != nil && model.account == nil ? Brand.warn : .secondary)
        .help("Account and settings")
    }
}

/// Shown when nothing is selected; the empty split teaches the idea.
struct Welcome: View {
    @Environment(TunnelStore.self) private var store
    @Binding var creating: Bool
    @State private var port = ""

    var body: some View {
        VStack(spacing: 28) {
            HStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("localhost:\(port.isEmpty ? "3000" : port)")
                        .font(.address(20))
                        .foregroundStyle(.white)
                    Text("On this Mac").font(.callout).foregroundStyle(.white.opacity(0.88))
                }
                .padding(22)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
                .background(Brand.localHalf)
                VStack(alignment: .leading, spacing: 6) {
                    Text("random.\(Brand.domain)")
                        .font(.address(20))
                        .foregroundStyle(Brand.plumInk.opacity(0.6))
                    Text("On the internet").font(.callout).foregroundStyle(.secondary)
                }
                .padding(22)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
                .background(Brand.publicHalf)
            }
            .frame(width: 520, height: 140)
            .clipShape(RoundedRectangle(cornerRadius: 14))
            .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(Color.primary.opacity(0.08)))

            VStack(spacing: 6) {
                Text("Give a local port a public URL")
                    .font(.title2.weight(.semibold))
                Text("Type the port your app listens on. Coyote opens a tunnel and copies the URL for you.")
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
            HStack {
                TextField("Port", text: $port, prompt: Text("3000"))
                    .textFieldStyle(.roundedBorder)
                    .font(.address(13))
                    .frame(width: 120)
                    .onSubmit(expose)
                Button("Expose", action: expose)
                    .buttonStyle(.borderedProminent)
                    .disabled(validateLocal(port) != nil)
                Button("New Tunnel…") { creating = true }
            }
        }
        .padding(40)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Brand.ground)
    }

    private func expose() {
        guard validateLocal(port) == nil else { return }
        let id = store.quickExpose(port.trimmingCharacters(in: .whitespaces))
        port = ""
        NotificationCenter.default.post(name: .coyoteSelectTunnel, object: id)
    }
}
