#if os(iOS) && !SKIP
import SwiftUI
import ImageIO

// Keep the full, uncropped thumbnail visible while loading the larger version.
struct UploadPeek {
    let source: URL
    let thumbnail: UIImage?
    let center: CGPoint
}

// Also compiled in the share extension. Decode thumbnails at display size.
struct UploadArtwork: View {
    let source: URL
    var large = false
    var cornerRadius: CGFloat = 0
    var placeholder: UIImage?
    var onLoad: ((UIImage) -> Void)?
    @State private var bitmap: UIImage?
    @State private var failed = false

    private static let session: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.httpShouldSetCookies = false
        #if DEBUG && targetEnvironment(simulator)
        if ProcessInfo.processInfo.arguments.contains("--test-library") { return .shared }
        #endif
        return URLSession(configuration: config)
    }()

    var body: some View {
        Color.secondary.opacity(large ? 0 : 0.1)
            .overlay {
                if let bitmap = bitmap ?? placeholder {
                    Image(uiImage: bitmap).resizable().aspectRatio(contentMode: large ? .fit : .fill)
                        .clipShape(RoundedRectangle(cornerRadius: cornerRadius))
                } else if failed {
                    Label("Preview unavailable", systemImage: "photo.badge.exclamationmark")
                        .font(.caption).multilineTextAlignment(.center)
                } else { ProgressView() }
            }
            .clipped()
            .task(id: source) {
                bitmap = nil
                failed = false
                do {
                    let image = try await Self.load(source, pixels: large ? 2048 : 420)
                    try Task.checkCancellation()
                    let loaded = UIImage(cgImage: image)
                    bitmap = loaded
                    onLoad?(loaded)
                } catch { if !Task.isCancelled { failed = true } }
            }
    }

    private nonisolated static func load(_ source: URL, pixels: Int) async throws -> CGImage {
        let input: CGImageSource?
        var temporary: URL?
        defer { if let temporary { try? FileManager.default.removeItem(at: temporary) } }
        if source.isFileURL {
            input = CGImageSourceCreateWithURL(source as CFURL, nil)
        } else {
            let (file, response) = try await session.download(from: source)
            temporary = file
            guard (response as? HTTPURLResponse)?.statusCode == 200 else {
                throw URLError(.badServerResponse)
            }
            input = CGImageSourceCreateWithURL(file as CFURL, nil)
        }
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: pixels
        ]
        guard let input,
              let image = CGImageSourceCreateThumbnailAtIndex(input, 0, options as CFDictionary)
        else { throw URLError(.cannotDecodeContentData) }
        return image
    }
}

// GestureState resets on release and on system cancellation.
struct UploadThumbnail: View {
    let source: URL
    let name: String
    let selected: Bool
    let held: GestureState<UploadPeek?>
    @Binding var inspected: URL?
    let tap: () -> Void
    @State private var thumbnail: UIImage?
    @State private var center = CGPoint.zero

    var body: some View {
        Color.clear.aspectRatio(1, contentMode: .fit)
            .overlay { UploadArtwork(source: source, onLoad: { thumbnail = $0 }) }
            .opacity(selected ? 0.58 : 1)
            .clipShape(RoundedRectangle(cornerRadius: 10))
            .overlay(alignment: .bottomTrailing) {
                if selected {
                    Image(systemName: "checkmark.circle.fill")
                        .symbolRenderingMode(.palette).foregroundStyle(.white, .black)
                        .background(.white, in: Circle()).padding(6)
                }
            }
            .onGeometryChange(for: CGPoint.self) { proxy in
                let frame = proxy.frame(in: .global)
                return CGPoint(x: frame.midX, y: frame.midY)
            } action: { center = $0 }
            .contentShape(Rectangle())
            .onTapGesture(perform: tap)
            .simultaneousGesture(LongPressGesture(minimumDuration: 0.32, maximumDistance: 12)
                .sequenced(before: DragGesture(minimumDistance: 0))
                .updating(held) { value, state, _ in
                    if case .second(true, _) = value { state = UploadPeek(source: source, thumbnail: thumbnail, center: center) }
                })
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(name)
            .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
            .accessibilityAction { tap() }
            .accessibilityAction(named: "Preview") { inspected = source }
    }
}

struct UploadPreview: View {
    let held: UploadPeek?
    @Binding var inspected: URL?

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ZStack {
            if let source = inspected ?? held?.source {
                GeometryReader { proxy in
                    let frame = proxy.frame(in: .global)
                    let center = held?.center ?? CGPoint(x: frame.midX, y: frame.midY)
                    let offset = CGSize(width: center.x - frame.midX, height: center.y - frame.midY)
                    let lift = AnyTransition.scale(scale: 0.28).combined(with: .offset(offset))
                    Rectangle().fill(.regularMaterial).ignoresSafeArea().transition(.opacity)
                    UploadArtwork(source: source, large: true, placeholder: held?.thumbnail)
                        .aspectRatio(held?.thumbnail.map { $0.size.width / $0.size.height }, contentMode: .fit)
                        .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
                        .shadow(color: .black.opacity(0.22), radius: 22, y: 8)
                        .padding(12)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel("Image preview")
                        .accessibilityIdentifier("uploadPreview")
                        .transition(reduceMotion ? .opacity : lift.combined(with: .opacity))
                    if inspected != nil {
                        Button("Close preview", systemImage: "xmark.circle.fill") { inspected = nil }
                            .labelStyle(.iconOnly).font(.title).frame(width: 48, height: 48).padding()
                            .frame(maxWidth: .infinity, alignment: .trailing)
                    }
                }
                .accessibilityAction(.escape) { inspected = nil }
                .transition(.opacity)
            }
        }
        .allowsHitTesting(inspected != nil)
        .sensoryFeedback(.impact(weight: .light), trigger: held != nil) { _, visible in visible }
        .animation(reduceMotion ? .easeOut(duration: 0.1) : .snappy(duration: 0.24), value: held != nil)
    }
}
#endif
