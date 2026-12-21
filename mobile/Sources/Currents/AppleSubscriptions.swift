#if os(iOS) && !SKIP
import Foundation
import SwiftUI
import StoreKit

@MainActor
enum AppleSubscriptions {
    static let plans = ["is.currents.app.pro.monthly", "is.currents.app.pro.yearly"]

    static func deliver(_ result: VerificationResult<StoreKit.Transaction>, api: CurrentsAPI) async throws {
        guard case .verified(let transaction) = result else {
            throw AppProblem(message: "Apple couldn’t verify the purchase.")
        }
        guard plans.contains(transaction.productID) else { return }
        #if DEBUG && targetEnvironment(simulator)
        if transaction.environment == .xcode && !LibraryTestFixture.enabled {
            throw AppProblem(message: "This is a local Xcode purchase. Use a physical iPhone to test Apple Sandbox with Currents.")
        }
        #endif
        let body = try JSONEncoder().encode(["signedTransactionInfo": result.jwsRepresentation])
        _ = try await api.request("/api/apple/transactions", method: "POST", body: body, type: "application/json")
        // Keep failed transactions unfinished so StoreKit redelivers them.
        await transaction.finish()
    }

    static func restore(api: CurrentsAPI) async throws -> Bool {
        var found = false
        for await result in StoreKit.Transaction.currentEntitlements {
            guard plans.contains(result.unsafePayloadValue.productID) else { continue }
            try await deliver(result, api: api)
            found = true
        }
        return found
    }

    static func observe(session: Session) async {
        guard let did = session.viewer?.did else { return }
        let api = session.api
        for await result in StoreKit.Transaction.updates {
            guard !Task.isCancelled, session.viewer?.did == did else { return }
            do {
                try await deliver(result, api: api)
                session.billingRevision += 1
            } catch { continue }
        }
    }

    static func retryUnfinished(api: CurrentsAPI) async {
        for await result in StoreKit.Transaction.unfinished {
            if Task.isCancelled { return }
            try? await deliver(result, api: api)
        }
    }
}

struct AppleSubscriptionView: View {
    @Environment(Session.self) private var session
    @Environment(\.scenePhase) private var phase
    @State private var status: SupporterStatus?
    @State private var products: [Product] = []
    @State private var selected = AppleSubscriptions.plans[0]
    @State private var managing = false
    @State private var busy = false
    @State private var message: String?
    @State private var unavailable = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 22) {
                Image("Wordmark", bundle: .module).renderingMode(.template).resizable()
                    .scaledToFit().frame(height: 27).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 8) {
                    Text("Currents Supporter").font(.title.bold()).accessibilityAddTraits(.isHeader)
                    Text(status?.subscribed == true ? "Thank you for supporting Currents." : "Help keep Currents independent and ad-free.")
                        .foregroundStyle(.secondary)
                }
                VStack(alignment: .leading, spacing: 14) {
                    Label("Unlimited color searches", systemImage: "paintpalette")
                    Label("Search your library by text", systemImage: "magnifyingglass")
                    Label("Find similar images in your library", systemImage: "square.on.square")
                }
                if let status {
                    if status.subscribed {
                        Label("Subscribed", systemImage: "checkmark.circle.fill").font(.headline)
                        if status.apple == true {
                            Button("Manage Apple subscription") { managing = true }
                                .buttonStyle(.bordered).buttonBorderShape(.capsule)
                        }
                        if status.hasPolar {
                            Text("Your subscription is billed through Polar.").foregroundStyle(.secondary)
                        }
                    } else if status.storeKit == true {
                        #if DEBUG && targetEnvironment(simulator)
                        if !LibraryTestFixture.enabled {
                            Text("Use a physical device for Apple Sandbox purchases. Simulator purchases won’t activate your Currents subscription.")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                        #endif
                        if products.isEmpty && !unavailable {
                            ProgressView("Loading plans").frame(maxWidth: .infinity)
                        }
                        if !products.isEmpty { options }
                        Button("Restore purchases") { Task { await restore() } }
                            .frame(maxWidth: .infinity, minHeight: 44)
                    } else {
                        Text("No active subscription").foregroundStyle(.secondary)
                    }
                }
                if (status == nil && !unavailable) || busy {
                    ProgressView().frame(maxWidth: .infinity)
                }
                if let message { Text(message).font(.callout) }
                if unavailable { Button("Try again") { Task { await load() } } }
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 20) { links }
                    VStack { links }
                }.font(.footnote).frame(maxWidth: .infinity)
            }.padding(24)
        }
        .background(CurrentsStyle.wash.ignoresSafeArea())
        .navigationTitle("Subscription").navigationBarTitleDisplayMode(.inline)
        .disabled(busy)
        .manageSubscriptionsSheet(isPresented: $managing)
        .task(id: session.billingRevision) { if !busy { await load() } }
        .onChange(of: managing) { _, shown in
            if !shown && !busy { Task { await load() } }
        }
        .onChange(of: phase) { _, value in
            if value == .active && !busy { Task { await load() } }
        }
    }

    @ViewBuilder private var links: some View {
        Link("Terms of Service", destination: CurrentsAPI.address("/terms")).frame(minHeight: 44)
        Link("Privacy Policy", destination: CurrentsAPI.address("/privacy")).frame(minHeight: 44)
    }

    private var options: some View {
        VStack(spacing: 12) {
            ForEach(products, id: \.id) { product in
                let monthly = product.id == AppleSubscriptions.plans[0]
                let chosen = product.id == selected
                Button { selected = product.id } label: {
                    HStack(spacing: 12) {
                        Image(systemName: chosen ? "checkmark.circle.fill" : "circle")
                            .font(.title2).accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 4) {
                            Text(monthly ? "Monthly" : "Yearly").font(.headline)
                            Text(monthly ? "\(product.displayPrice) per month" : "\(product.displayPrice) per year")
                                .font(.subheadline).foregroundStyle(.secondary)
                        }
                        Spacer()
                    }
                    .padding(16)
                    .background(CurrentsStyle.surface, in: RoundedRectangle(cornerRadius: 18))
                    .overlay(RoundedRectangle(cornerRadius: 18).stroke(chosen ? Color.primary : Color.secondary.opacity(0.25), lineWidth: chosen ? 2 : 1))
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(chosen ? .isSelected : [])
            }
            if let product = products.first(where: { $0.id == selected }) {
                Button { Task { await purchase(product) } } label: {
                    Text("Subscribe").font(.headline).frame(maxWidth: .infinity, minHeight: 44)
                }
                .buttonStyle(.borderedProminent).buttonBorderShape(.capsule)
                .tint(CurrentsStyle.ink).foregroundStyle(CurrentsStyle.wash)
            }
            Text("Billed through Apple. Renews automatically until cancelled. Manage or cancel in your Apple Account subscriptions.")
                .font(.footnote).foregroundStyle(.secondary)
        }
    }

    private func load() async {
        if unavailable { message = nil }
        unavailable = false
        do {
            let current = try await session.api.supporterStatus()
            try Task.checkCancellation()
            status = current
            if current.storeKit == true && !current.subscribed {
                let plans = try await Product.products(for: AppleSubscriptions.plans)
                try Task.checkCancellation()
                products = AppleSubscriptions.plans.compactMap { id in plans.first { $0.id == id && $0.type == .autoRenewable } }
                guard let first = products.first else { throw AppProblem(message: "Plans aren’t available right now.") }
                if !products.contains(where: { $0.id == selected }) { selected = first.id }
            }
        } catch {
            if !Task.isCancelled { unavailable = true; message = session.message(for: error) }
        }
    }

    private func purchase(_ product: Product) async {
        guard !busy else { return }
        busy = true
        message = nil
        defer { busy = false }
        let api = session.api
        do {
            // Recover an existing Apple purchase before presenting another checkout.
            if try await AppleSubscriptions.restore(api: api) { await load(); return }
            let data = try await api.request("/api/apple/account", method: "POST")
            struct Account: Decodable { let appAccountToken: UUID }
            let token = try JSONDecoder().decode(Account.self, from: data).appAccountToken
            switch try await product.purchase(options: [.appAccountToken(token)]) {
            case .success(let result):
                try await AppleSubscriptions.deliver(result, api: api)
                session.billingRevision += 1
                await load()
            case .pending: message = "Waiting for purchase approval."
            case .userCancelled: break
            @unknown default: message = "Check your Apple subscription before trying again."
            }
        } catch {
            message = session.message(for: error)
            await load()
        }
    }

    private func restore() async {
        guard !busy else { return }
        busy = true
        message = nil
        defer { busy = false }
        let api = session.api
        do {
            try await AppStore.sync()
            if try await AppleSubscriptions.restore(api: api) {
                session.billingRevision += 1
                await load()
            } else { message = "No active Currents subscription was found for this Apple Account." }
        } catch { message = session.message(for: error) }
    }
}
#endif
