import StoreKit
import StoreKitTest
import XCTest

final class SubscriptionTests: XCTestCase {
    @MainActor func testLocalPurchase() async throws {
        let session = try SKTestSession(configurationFileNamed: "Currents")
        session.disableDialogs = true
        session.clearTransactions()
        defer { session.clearTransactions() }
        let ids = ["is.currents.app.pro.monthly", "is.currents.app.pro.yearly"]
        let plans = try await Product.products(for: ids)
        XCTAssertEqual(plans.count, 2)
        let token = UUID()
        let plan = try XCTUnwrap(plans.first { $0.id == ids[1] })
        let transaction: StoreKit.Transaction
        do {
            transaction = try await session.buyProduct(identifier: plan.id, options: [.appAccountToken(token)])
        } catch StoreKitError.notEntitled {
            throw XCTSkip("Local StoreKit test automation unavailable in this runtime")
        }
        XCTAssertEqual(transaction.environment, .xcode)
        XCTAssertEqual(transaction.appAccountToken, token)
        XCTAssertEqual(transaction.productID, plan.id)
        await transaction.finish()
        try session.forceRenewalOfSubscription(productIdentifier: plan.id)
        let renewal = try await waitForTransaction(plan.id) { $0.id != transaction.id }
        XCTAssertEqual(renewal.originalID, transaction.originalID)
        try session.refundTransaction(identifier: UInt(renewal.id))
        _ = try await waitForTransaction(plan.id) { $0.id == renewal.id && $0.revocationDate != nil }
    }

    private func waitForTransaction(_ id: String, matching: (StoreKit.Transaction) -> Bool) async throws -> StoreKit.Transaction {
        for _ in 0..<50 {
            if case .verified(let transaction) = await StoreKit.Transaction.latest(for: id), matching(transaction) {
                return transaction
            }
            try await Task.sleep(for: .milliseconds(200))
        }
        throw NSError(domain: "StoreKit test timed out waiting for transaction", code: 1)
    }
}
