import SwiftUI

#if os(iOS) && !SKIP
import UIKit
#endif

struct RefreshableScrollView<Content: View>: View {
    let refresh: () async -> Void
    var softTopEdge = false
    @ViewBuilder let content: () -> Content

    #if os(iOS) && !SKIP
    @State private var pull: CGFloat = 0
    @State private var refreshing = false
    #endif

    var body: some View {
        #if os(iOS) && !SKIP
        scrollView
        .scrollBounceBehavior(.always)
        .overlay(alignment: .top) {
            if !refreshing && pull >= 16 {
                ProgressView()
                    .padding(.top, max(0, (min(pull, 64) - 20) / 2))
                    .opacity(min(1, pull / 60))
                    .accessibilityHidden(true)
                    .allowsHitTesting(false)
            }
        }
        .safeAreaInset(edge: .top, spacing: 0) {
            if refreshing {
                ProgressView()
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .accessibilityLabel("Refreshing")
                    .accessibilityIdentifier("pullToRefreshIndicator")
            }
        }
        #else
        ScrollView { content() }
            .refreshable { await refresh() }
        #endif
    }

    #if os(iOS) && !SKIP
    @ViewBuilder private var scrollView: some View {
        let scroll = ScrollView {
            content().background(ScrollRefreshGesture(pulled: { pull = $0 }, refresh: refreshFromPull))
        }
        if #available(iOS 26, *), softTopEdge {
            scroll.scrollEdgeEffectStyle(.soft, for: .top)
        } else {
            scroll
        }
    }

    private func refreshFromPull() async {
        guard !refreshing else { return }
        refreshing = true
        defer { refreshing = false }
        await refresh()
    }
    #endif
}

#if os(iOS) && !SKIP
// Observe the ScrollView's own pan so pull-to-refresh never competes with scrolling.
private struct ScrollRefreshGesture: UIViewRepresentable {
    let pulled: (CGFloat) -> Void
    let refresh: () async -> Void

    func makeCoordinator() -> Coordinator { Coordinator(pulled: pulled, refresh: refresh) }

    func makeUIView(context: Context) -> ScrollViewProbe {
        let view = ScrollViewProbe()
        view.isUserInteractionEnabled = false
        view.onAttach = context.coordinator.attach
        return view
    }

    func updateUIView(_ view: ScrollViewProbe, context: Context) {
        context.coordinator.pulled = pulled
        context.coordinator.refresh = refresh
        view.attachToScrollView()
    }

    static func dismantleUIView(_ view: ScrollViewProbe, coordinator: Coordinator) {
        coordinator.detach()
    }

    @MainActor final class Coordinator: NSObject {
        var pulled: (CGFloat) -> Void
        var refresh: () async -> Void
        private weak var scrollView: UIScrollView?
        private var pullDistance: CGFloat = 0
        private var task: Task<Void, Never>?

        init(pulled: @escaping (CGFloat) -> Void, refresh: @escaping () async -> Void) {
            self.pulled = pulled
            self.refresh = refresh
        }

        func attach(_ scrollView: UIScrollView) {
            guard self.scrollView !== scrollView else { return }
            detach()
            self.scrollView = scrollView
            scrollView.panGestureRecognizer.addTarget(self, action: #selector(observePull(_:)))
        }

        func detach() {
            task?.cancel()
            scrollView?.panGestureRecognizer.removeTarget(self, action: #selector(observePull(_:)))
            scrollView = nil
        }

        @objc private func observePull(_ gesture: UIPanGestureRecognizer) {
            guard let scrollView, task == nil else { return }
            switch gesture.state {
            case .began:
                pullDistance = 0
            case .changed:
                let offset = scrollView.contentOffset.y + scrollView.adjustedContentInset.top
                pullDistance = max(pullDistance, -offset)
                pulled(max(0, -offset))
            case .ended:
                pulled(0)
                guard pullDistance >= 60, gesture.translation(in: scrollView).y > 0 else { return }
                task = Task {
                    defer { task = nil }
                    await refresh()
                }
            case .cancelled, .failed:
                pulled(0)
            default:
                break
            }
        }
    }
}

final class ScrollViewProbe: UIView {
    var onAttach: ((UIScrollView) -> Void)?

    override func didMoveToWindow() {
        super.didMoveToWindow()
        attachToScrollView()
    }

    func attachToScrollView() {
        guard window != nil else { return }
        var ancestor = superview
        while let view = ancestor {
            if let scrollView = view as? UIScrollView {
                onAttach?(scrollView)
                return
            }
            ancestor = view.superview
        }
    }
}
#endif
