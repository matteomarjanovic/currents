import SwiftUI
#if os(iOS) && !SKIP
import UIKit
#endif

#if !SKIP
struct OrganizeSquareGrid<Tile: View>: View {
    let saves: [Save]
    let columns: Int
    let width: CGFloat
    let selecting: Bool
    @Binding var selected: Set<String>
    @ViewBuilder let tile: (Save) -> Tile
    @State private var sweep: Sweep?

    private let gap: CGFloat = 2
    private var side: CGFloat { max(1, (width - gap * CGFloat(columns + 1)) / CGFloat(columns)) }

    private struct Sweep {
        let start: Int?
        let original: Set<String>
    }

    var body: some View {
        LazyVGrid(columns: Array(repeating: GridItem(.fixed(side), spacing: gap), count: columns), spacing: gap) {
            ForEach(saves) { save in tile(save).frame(width: side, height: side) }
        }
        #if os(iOS)
        .background(OrganizeSweepGesture(enabled: selecting, update: updateSweep, ended: { sweep = nil }))
        #else
        .simultaneousGesture(
            DragGesture(minimumDistance: 12)
                .onChanged { drag in
                    if sweep == nil && abs(drag.translation.width) <= abs(drag.translation.height) {
                        sweep = Sweep(start: nil, original: selected)
                    }
                    updateSweep(from: drag.startLocation, to: drag.location)
                }
                .onEnded { _ in sweep = nil },
            including: selecting ? .all : .none
        )
        #endif
        .padding(.horizontal, gap)
        .onChange(of: selecting) { _, value in if !value { sweep = nil } }
    }

    private func updateSweep(from point: CGPoint, to location: CGPoint) {
        guard selecting, !saves.isEmpty else { return }
        if sweep == nil {
            sweep = Sweep(start: index(at: point), original: selected)
        }
        guard let sweep, let start = sweep.start, saves.indices.contains(start) else { return }
        let end = index(at: location)
        let range = saves[min(start, end)...max(start, end)].map(\.uri)
        selected = sweep.original.contains(saves[start].uri)
            ? sweep.original.subtracting(range) : sweep.original.union(range)
    }

    private func index(at point: CGPoint) -> Int {
        let step = side + gap
        let column = max(0, min(columns - 1, Int(point.x / step)))
        let row = max(0, Int(point.y / step))
        return min(saves.count - 1, row * columns + column)
    }
}

#if os(iOS)
private struct OrganizeSweepGesture: UIViewRepresentable {
    let enabled: Bool
    let update: (CGPoint, CGPoint) -> Void
    let ended: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIView(context: Context) -> ScrollViewProbe {
        let probe = ScrollViewProbe()
        probe.isUserInteractionEnabled = false
        let coordinator = context.coordinator
        coordinator.grid = probe
        probe.onAttach = coordinator.attach
        return probe
    }

    func updateUIView(_ probe: ScrollViewProbe, context: Context) {
        let coordinator = context.coordinator
        coordinator.update = update
        coordinator.ended = ended
        coordinator.pan.isEnabled = enabled
        probe.attachToScrollView()
    }

    static func dismantleUIView(_ probe: ScrollViewProbe, coordinator: Coordinator) {
        coordinator.pan.view?.removeGestureRecognizer(coordinator.pan)
    }

    @MainActor final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        weak var grid: UIView?
        var update: ((CGPoint, CGPoint) -> Void)?
        var ended: (() -> Void)?
        private var start = CGPoint.zero
        private weak var scrollingPan: UIPanGestureRecognizer?
        lazy var pan: UIPanGestureRecognizer = {
            let gesture = UIPanGestureRecognizer(target: self, action: #selector(swept(_:)))
            gesture.delegate = self
            gesture.maximumNumberOfTouches = 1
            gesture.isEnabled = false
            return gesture
        }()

        func attach(_ scrollView: UIScrollView) {
            guard pan.view !== scrollView else { return }
            scrollingPan = scrollView.panGestureRecognizer
            scrollView.addGestureRecognizer(pan)
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
            guard let grid else { return false }
            start = touch.location(in: grid)
            return grid.bounds.contains(start)
        }

        func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
            let velocity = pan.velocity(in: grid)
            return abs(velocity.x) > abs(velocity.y)
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer,
                               shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer) -> Bool {
            otherGestureRecognizer === scrollingPan
        }

        @objc private func swept(_ gesture: UIPanGestureRecognizer) {
            guard let grid else { return }
            switch gesture.state {
            case .began, .changed:
                update?(start, gesture.location(in: grid))
            case .ended:
                update?(start, gesture.location(in: grid))
                ended?()
            case .cancelled, .failed:
                ended?()
            default:
                break
            }
        }
    }
}
#endif
#endif
