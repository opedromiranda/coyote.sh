//
//  Store.swift
//  Coyote
//
//  The App Store side of signing in. Coyote has no accounts of its own: the
//  App Store's signed records are the identity (AppTransaction) and the
//  proof of Pro (subscription transactions). The server checks Apple's
//  signatures, so the app just passes the records on.
//

import StoreKit

nonisolated enum ProductID {
    static let monthly = "CoyotePro"
    static let yearly = "CoyotePro_Yearly"
    static let all = [monthly, yearly]
}

/// The signed records to sign in with, as JWS strings.
nonisolated struct StoreRecords: Sendable {
    var appTransaction: String
    var transactions: [String]

    /// Reads the records StoreKit has on this Mac. `fromAppStore` asks the
    /// App Store for a fresh app record instead; it may ask the user to sign
    /// in to their Apple Account, so use it only when the user asked to retry.
    static func current(fromAppStore: Bool = false) async throws -> StoreRecords {
        let app = fromAppStore ? try await AppTransaction.refresh() : try await AppTransaction.shared

        // Unverified records go along too: the server verifies them itself
        // and ignores what doesn't hold up.
        var transactions: [String] = []
        for await entitlement in Transaction.currentEntitlements
        where ProductID.all.contains(entitlement.unsafePayloadValue.productID) {
            transactions.append(entitlement.jwsRepresentation)
        }
        return StoreRecords(appTransaction: app.jwsRepresentation, transactions: transactions)
    }
}
