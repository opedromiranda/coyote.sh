//
//  TunnelEditor.swift
//  Coyote
//

import SwiftUI

/// Create or edit a tunnel: the address on this Mac, the subdomain to ask for,
/// and whether it starts with the app.
struct TunnelEditor: View {
    @Environment(TunnelStore.self) private var store
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    let original: SavedTunnel?
    let onSave: (UUID) -> Void
    @State private var draft: SavedTunnel
    @State private var touched = false

    init(tunnel: SavedTunnel?, onSave: @escaping (UUID) -> Void) {
        original = tunnel
        self.onSave = onSave
        _draft = State(initialValue: tunnel ?? SavedTunnel(local: ""))
    }

    private var error: String? { validateLocal(draft.local) }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    TextField("Name", text: $draft.label, prompt: Text(draft.local.isEmpty && draft.subdomain.isEmpty ? "My app" : draft.name))
                }

                Section {
                    TextField("Local port", text: $draft.local, prompt: Text("3000"))
                        .font(.address(13))
                        .onChange(of: draft.local) { touched = true }
                    if touched, let error {
                        Text(error)
                            .font(.caption)
                            .foregroundStyle(Brand.error)
                    }
                } footer: {
                    Text("A port on this Mac, or host:port for another device on your network.")
                        .foregroundStyle(.secondary)
                }

                Section {
                    Picker("Subdomain", selection: $draft.subdomain) {
                        Text("Random").tag("")
                        if !store.reservations.isEmpty { Divider() }
                        ForEach(store.reservations, id: \.self) { name in
                            Text("\(name).\(Brand.domain)").tag(name)
                        }
                        // Keep a subdomain that is no longer reserved selectable, so it is visible.
                        if !draft.subdomain.isEmpty, !store.reservations.contains(draft.subdomain) {
                            Text("\(draft.subdomain).\(Brand.domain)").tag(draft.subdomain)
                        }
                    }
                } footer: {
                    subdomainFooter
                }

                Section {
                    Toggle("Start when Coyote opens", isOn: $draft.startAtLaunch)
                }
            }
            .formStyle(.grouped)

            HStack {
                if original != nil {
                    Text("Changes reconnect a running tunnel.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                if original == nil {
                    Button("Save") { commit(start: false) }
                        .disabled(error != nil)
                    Button("Save and Start") { commit(start: true) }
                        .keyboardShortcut(.defaultAction)
                        .disabled(error != nil)
                } else {
                    Button("Save") { commit(start: false) }
                        .keyboardShortcut(.defaultAction)
                        .disabled(error != nil)
                }
            }
            .padding(.horizontal, 20)
            .padding(.bottom, 18)
        }
        .frame(width: 440)
        .navigationTitle(original == nil ? "New Tunnel" : "Edit Tunnel")
    }

    @ViewBuilder private var subdomainFooter: some View {
        if !model.isPro {
            Text("Free tunnels get a random subdomain. Coyote Pro keeps subdomains that stay yours.")
                .foregroundStyle(.secondary)
        } else if let error = store.reservationsError {
            Text("Couldn't load your reserved subdomains: \(error)")
                .foregroundStyle(Brand.error)
        } else if store.reservations.isEmpty {
            Text("No reserved subdomains yet.")
                .foregroundStyle(.secondary)
        } else {
            Text("A random subdomain changes every time the tunnel starts.")
                .foregroundStyle(.secondary)
        }
    }

    private func commit(start: Bool) {
        draft.local = draft.local.trimmingCharacters(in: .whitespaces)
        draft.label = draft.label.trimmingCharacters(in: .whitespaces)
        // Every saved tunnel has a name; an empty field takes the suggestion shown.
        if draft.label.isEmpty { draft.label = draft.name }
        if original == nil {
            onSave(store.add(draft, start: start))
        } else {
            store.update(draft)
            onSave(draft.id)
        }
        dismiss()
    }
}
