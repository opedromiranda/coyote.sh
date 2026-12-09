//
//  AppModel.swift
//  Coyote
//
//  The app's state: the engine, and who this copy is signed in as.
//

import Foundation
import StoreKit

@Observable
final class AppModel {
    let engine: Engine
    let tunnels: TunnelStore

    /// The plan and limits from the last sign-in. Kept when a later
    /// refresh fails, so a network blip doesn't drop the user to Free.
    private(set) var account: Account?
    /// Why the last sign-in failed, if it did.
    private(set) var problem: EngineError?
    private(set) var isSigningIn = false

    private var lastRefresh: Task<Void, Never>?

    init(server: URL = AppModel.server) {
        engine = Engine(server: server)
        tunnels = TunnelStore(engine: engine)

        // Purchases made elsewhere (another Mac, Family Sharing), renewals,
        // refunds and Ask to Buy approvals arrive here, for as long as the
        // app runs.
        Task { [weak self] in
            for await update in Transaction.updates {
                if case .verified(let transaction) = update {
                    await transaction.finish()
                }
                await self?.refresh()
            }
        }
        Task { await refresh() }
    }

    var isPro: Bool { account?.plan == .pro }

    /// Signs in again with the current App Store records. Calls run one
    /// after another, so the latest records always win.
    func refresh(fromAppStore: Bool = false) async {
        let previous = lastRefresh
        let next = Task {
            await previous?.value
            await signIn(fromAppStore: fromAppStore)
        }
        lastRefresh = next
        await next.value
    }

    /// Restores purchases: syncs with the App Store, then signs in again.
    /// May ask the user to sign in to their Apple Account.
    func restorePurchases() async {
        do {
            try await AppStore.sync()
        } catch StoreKitError.userCancelled {
            return
        } catch {
            problem = .unavailable("Couldn't reach the App Store to restore purchases. \(error.localizedDescription)")
            return
        }
        await refresh()
    }

    /// Handles a purchase made in the paywall.
    func purchased(_ result: Result<Product.PurchaseResult, any Error>) async {
        guard case .success(.success(let verification)) = result else { return }
        if case .verified(let transaction) = verification {
            await transaction.finish()
        }
        await refresh()
    }

    private func signIn(fromAppStore: Bool) async {
        isSigningIn = true
        defer { isSigningIn = false }

        let records: StoreRecords
        do {
            records = try await StoreRecords.current(fromAppStore: fromAppStore)
        } catch {
            problem = .unavailable("Couldn't read this Mac's App Store record for Coyote. \(error.localizedDescription)")
            return
        }
        do {
            let account = try await engine.startSession(appTransaction: records.appTransaction, transactions: records.transactions)
            self.account = account
            problem = nil
            await tunnels.signedIn(as: account)
        } catch {
            problem = error as? EngineError ?? .unavailable(error.localizedDescription)
        }
    }
}

extension AppModel {
    /// Coyote's API. Override it with the launch argument
    /// `-CoyoteServer http://localhost:8080` (Scheme → Run → Arguments).
    static var server: URL {
        if let override = UserDefaults.standard.string(forKey: "CoyoteServer"), let url = URL(string: override) {
            return url
        }
        #if DEBUG
        return URL(string: "http://localhost:8080")!
        #else
        return URL(string: "https://api.coyote.sh")!
        #endif
    }

    /// True when the app is only hosting unit tests: it then starts no
    /// engine, so the tests can start their own.
    static var isHostingTests: Bool {
        ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil
    }
}
