//
//  CoyoteApp.swift
//  Coyote
//
//  Created by Pedro Miranda on 2026-12-09.
//

import SwiftUI

@main
struct CoyoteApp: App {
    // Created at launch, so StoreKit updates are heard from the start.
    // Not created when the app only hosts unit tests.
    @State private var model: AppModel? = AppModel.isHostingTests ? nil : AppModel()

    var body: some Scene {
        Window("Coyote", id: "main") {
            if let model {
                MainWindow()
                    .environment(model)
                    .environment(model.tunnels)
                    .tint(Brand.action)
            }
        }
        .defaultSize(width: 980, height: 640)
        .commands { TunnelCommands() }

        Settings {
            if let model {
                AccountSettings()
                    .environment(model)
                    .environment(model.tunnels)
                    .tint(Brand.action)
            }
        }
    }
}

struct TunnelCommands: Commands {
    @Environment(\.openWindow) private var openWindow

    var body: some Commands {
        CommandGroup(replacing: .newItem) {
            Button("New Tunnel…") {
                openWindow(id: "main")
                NSApp.activate()
                // Let a freshly opened window subscribe before asking it for the sheet.
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) {
                    NotificationCenter.default.post(name: .coyoteNewTunnel, object: nil)
                }
            }
            .keyboardShortcut("n")
        }
    }
}
