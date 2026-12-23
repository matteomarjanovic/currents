import SwiftUI
#if os(iOS) && !SKIP
import UIKit
#endif

func destructiveMenuSymbol(_ name: String) -> Image {
    #if os(iOS) && !SKIP
    // UIKit menus preserve the color of an original-rendering action image.
    if let symbol = UIImage(systemName: name) {
        return Image(uiImage: symbol.withTintColor(.systemRed, renderingMode: .alwaysOriginal))
            .renderingMode(.original)
    }
    #endif
    return Image(systemName: name)
}

enum CurrentsStyle {
    #if SHARE_EXTENSION
    private static let assets = Bundle.main
    #else
    private static let assets = Bundle.module
    #endif
    static let paper = Color("Paper", bundle: assets)
    static let wash = Color("Wash", bundle: assets)
    static let ink = Color("Ink", bundle: assets)
    static let fill = Color("ButtonFill", bundle: assets)
    static let surface = Color("Surface", bundle: assets)
    static let muted = Color("Muted", bundle: assets)
    static let subtle = Color("Subtle", bundle: assets)

    static func font(_ size: CGFloat, relativeTo: Font.TextStyle = .body) -> Font {
        Font.custom("InstrumentSans-Regular", size: size, relativeTo: relativeTo)
    }
}

enum FeedLevel: String, CaseIterable {
    case personal = "For you", general = "Discover", collection = "Collection"
}

struct CenteredProgress: View {
    let title: LocalizedStringKey

    var body: some View {
        VStack(spacing: 8) {
            ProgressView().accessibilityHidden(true)
            Text(title)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
        }
        .padding(16)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

enum OrganizeGridStyle: String, CaseIterable {
    case square, aspectRatio, masonry

    var title: String {
        switch self {
        case .square: return "Square Grid"
        case .aspectRatio: return "Aspect Ratio Grid"
        case .masonry: return "Masonry Grid"
        }
    }
}

struct SolidPill: View {
    let title: String
    var body: some View {
        Text(title).font(CurrentsStyle.font(17)).fontWeight(.semibold)
            .padding(.horizontal, 32).padding(.vertical, 12)
            .frame(minWidth: 112, minHeight: 48)
            .foregroundStyle(CurrentsStyle.surface).background(CurrentsStyle.fill).clipShape(Capsule())
    }
}

extension View {
    @ViewBuilder func sheetConfirmationStyle() -> some View {
        #if !SKIP
        if #available(iOS 26, macOS 26, *) {
            buttonStyle(.glassProminent).tint(CurrentsStyle.fill).foregroundStyle(CurrentsStyle.surface)
        } else {
            buttonStyle(.borderedProminent).tint(CurrentsStyle.fill).foregroundStyle(CurrentsStyle.surface)
        }
        #else
        buttonStyle(.borderedProminent).tint(CurrentsStyle.fill).foregroundStyle(CurrentsStyle.surface)
        #endif
    }

    func inlineTitle() -> some View {
        #if os(iOS) || SKIP
        self.navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }
}
