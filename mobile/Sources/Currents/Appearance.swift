import SwiftUI

enum CurrentsStyle {
    static let paper = Color("Paper", bundle: .module)
    static let wash = Color("Wash", bundle: .module)
    static let ink = Color("Ink", bundle: .module)
    static let fill = Color("ButtonFill", bundle: .module)
    static let surface = Color("Surface", bundle: .module)
    static let muted = Color("Muted", bundle: .module)
    static let subtle = Color("Subtle", bundle: .module)

    static func font(_ size: CGFloat, relativeTo: Font.TextStyle = .body) -> Font {
        Font.custom("InstrumentSans-Regular", size: size, relativeTo: relativeTo)
    }
}

enum FeedLevel: String, CaseIterable {
    case personal = "Personal", general = "General", collection = "Collection"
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
        Text(title).font(CurrentsStyle.font(14)).fontWeight(.semibold)
            .padding(.horizontal, 20).padding(.vertical, 9)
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
