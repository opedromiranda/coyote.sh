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
        WindowGroup {
            if let model {
                ContentView()
                    .environment(model)
            }
        }
    }
}
