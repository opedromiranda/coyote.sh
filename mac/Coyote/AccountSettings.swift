//
//  AccountSettings.swift
//  Coyote
//
//  The Account tab of Settings: plan, limits, upgrade and restore.
//

import SwiftUI

struct AccountSettings: View {
    @Environment(AppModel.self) private var model
    @State private var showingPro = false

    var body: some View {
        Form {
            Section("Account") {
                if let account = model.account {
                    LabeledContent("Plan", value: account.plan == .pro ? "Coyote Pro" : "Free")
                    LabeledContent("Tunnels at once", value: account.limits.tunnels.formatted())
                    LabeledContent("Reserved subdomains", value: account.limits.reservations.formatted())
                    if let until = account.proUntil {
                        LabeledContent("Pro until", value: until.formatted(date: .abbreviated, time: .shortened))
                    }
                } else if model.isSigningIn {
                    LabeledContent("Signing in…") { ProgressView().controlSize(.small) }
                } else {
                    Text("Not signed in")
                        .foregroundStyle(.secondary)
                }
            }

            if let problem = model.problem {
                Section {
                    Label(problem.message, systemImage: "exclamationmark.triangle")
                        .foregroundStyle(.red)
                    Button("Try Again") {
                        Task { await model.refresh(fromAppStore: true) }
                    }
                    .disabled(model.isSigningIn)
                }
            }

            Section {
                if !model.isPro {
                    Button("Upgrade to Pro…") { showingPro = true }
                }
                Button("Restore Purchases") {
                    Task { await model.restorePurchases() }
                }
                .disabled(model.isSigningIn)
            }
        }
        .formStyle(.grouped)
        .frame(width: 460)
        .fixedSize(horizontal: false, vertical: true)
        .sheet(isPresented: $showingPro) {
            ProView()
        }
    }
}
