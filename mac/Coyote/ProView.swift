//
//  ProView.swift
//  Coyote
//
//  The Pro paywall. StoreKit's own view shows the prices, the renewal terms
//  and Restore Purchases, as App Review expects.
//

import StoreKit
import SwiftUI

struct ProView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SubscriptionStoreView(productIDs: ProductID.all) {
            VStack(spacing: 8) {
                Text("Coyote Pro")
                    .font(.largeTitle.bold())
                Text("Up to 10 tunnels at once, and subdomains that stay yours.")
                    .font(.title3)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
            .padding()
        }
        .storeButton(.visible, for: .restorePurchases)
        .onInAppPurchaseCompletion { _, result in
            await model.purchased(result)
            if case .success(.success) = result {
                dismiss()
            }
        }
        .frame(minWidth: 440, minHeight: 520)
    }
}
